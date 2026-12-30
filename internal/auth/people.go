package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

func (s *Service) PeopleRoutes(mux *http.ServeMux) {
	const people = "/whisperwell/1/people"
	mux.HandleFunc("GET "+people, s.Require(s.listPeople))
	mux.HandleFunc("POST "+people, s.Require(signedInOnly(s.createPerson)))
	mux.HandleFunc("PUT "+people+"/{userId}", s.Require(signedInOnly(s.changeAccount)))
	mux.HandleFunc("POST "+people+"/{userId}/link", s.Require(signedInOnly(s.passwordLink)))
	mux.HandleFunc("PUT /whisperwell/1/password", s.Require(signedInOnly(s.changePassword)))
	mux.HandleFunc("POST /whisperwell/1/password", httpapi.Handle(s.resetPassword))
	mux.HandleFunc("POST /whisperwell/1/password/forgotten", httpapi.Handle(s.forgottenPassword))
}

var adminOnly = httpapi.Fail(403, "Only server administrators can manage accounts.")
var missingPerson = httpapi.Fail(404, "The person was not found.")

func (s *Service) listPeople(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator {
		return adminOnly
	}
	return s.PeoplePage(w, r, u, "true")
}

// PeoplePage answers with a page of the people for whom where is true. It is SQL
// about users as u, and its arguments start at $1. Only administrators may ask.
func (s *Service) PeoplePage(w http.ResponseWriter, r *http.Request, viewer User, where string, args ...any) error {
	q := r.URL.Query()
	start, size, err := httpapi.Page(q, 25, 100)
	if err != nil {
		return err
	}
	n := len(args)
	from := fmt.Sprintf(` FROM users u WHERE (%s) AND EXISTS (SELECT FROM users v WHERE v.user_id = $%d AND v.administrator AND v.active)
		AND (strpos(lower(u.display_name), lower($%d)) > 0 OR strpos(u.email::text, lower($%d)) > 0)`, where, n+1, n+2, n+2)
	args = append(args, viewer.ID, q.Get("query"))
	out := api.PeoplePage{StartAt: start, MaxResults: size}
	if err := s.DB.QueryRow(r.Context(), "SELECT count(*)"+from, args...).Scan(&out.Total); err != nil {
		return err
	}
	rows, err := s.DB.Query(r.Context(), "SELECT "+Columns+", EXISTS (SELECT FROM oidc_links l WHERE l.user_id = u.user_id)"+from+
		fmt.Sprintf(" ORDER BY lower(u.display_name), u.user_id LIMIT $%d OFFSET $%d", n+3, n+4), append(args, size, start)...)
	if err != nil {
		return err
	}
	out.Values, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Person, error) {
		var v User
		var linked bool
		err := row.Scan(&v.ID, &v.Email, &v.DisplayName, &v.Administrator, &v.Active, &v.TimeZone, &linked)
		return api.Person{User: v.API(viewer), Administrator: v.Administrator, OidcLinked: linked}, err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, 200, out)
	return nil
}

// Administer runs one change to accounts or groups at a time, and checks the
// caller again after waiting.
func (s *Service) Administer(ctx context.Context, u User, change func(pgx.Tx) error) error {
	if !u.Administrator {
		return adminOnly
	}
	return s.begin(ctx, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, u.ID, "api"); err != nil {
			return err
		}
		if err := lockAdministration(ctx, tx); err != nil {
			return err
		}
		var allowed bool
		if err := tx.QueryRow(ctx, "SELECT active AND administrator FROM users WHERE user_id = $1", u.ID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return adminOnly
		}
		return change(tx)
	})
}

func (s *Service) createPerson(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator {
		return adminOnly
	}
	in, err := httpapi.Read[api.Invitation](w, r)
	if err != nil {
		return err
	}
	person := User{DisplayName: strings.TrimSpace(in.Name), Email: strings.TrimSpace(in.Email), Administrator: in.Administrator, Active: true}
	if person.DisplayName == "" {
		return httpapi.Invalid(map[string]string{"name": "Enter a name."})
	}
	if a, err := mail.ParseAddress(person.Email); err != nil || a.Address != person.Email {
		return httpapi.Invalid(map[string]string{"email": "Enter a valid email address."})
	}
	ctx := r.Context()
	token := newSecret()
	err = s.Administer(ctx, u, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO users(email, display_name, password_hash, administrator)
		VALUES ($1, $2, $3, $4) RETURNING user_id`, person.Email, person.DisplayName, "", person.Administrator).Scan(&person.ID)
		if err != nil {
			return err
		}
		if err := passwordsAllowed(ctx, tx); err == errNoPasswords {
			token = "" // the account is all they need
			return nil
		} else if err != nil {
			return err
		}
		return issueLink(ctx, tx, person.ID, token)
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "users_email" {
		return httpapi.Invalid(map[string]string{"email": "Another account uses this address."})
	}
	if err != nil {
		return err
	}
	httpapi.JSON(w, 200, api.PasswordLink{Token: token})
	return nil
}

func issueLink(ctx context.Context, tx pgx.Tx, id int64, token string) error {
	done, err := tx.Exec(ctx, `UPDATE users SET reset_hash = $2, reset_until = clock_timestamp() + interval '168 hours'
		WHERE user_id = $1 AND active`, id, hashSecret(token))
	if err == nil && done.RowsAffected() == 0 {
		return missingPerson
	}
	return err
}

func (s *Service) passwordLink(w http.ResponseWriter, r *http.Request, u User) error {
	token := newSecret()
	err := s.Administer(r.Context(), u, func(tx pgx.Tx) error {
		if err := passwordsAllowed(r.Context(), tx); err != nil {
			return err
		}
		return issueLink(r.Context(), tx, httpapi.ID(r, "userId"), token)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, 200, api.PasswordLink{Token: token})
	return nil
}

func (s *Service) changeAccount(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator {
		return adminOnly
	}
	body, err := httpapi.Read[api.AccountChange](w, r)
	if err != nil {
		return err
	}
	if body.Active == nil && body.Administrator == nil {
		return httpapi.Fail(400, "Choose an account change.")
	}
	ctx, id := r.Context(), httpapi.ID(r, "userId")
	err = s.Administer(ctx, u, func(tx pgx.Tx) error {
		var active bool
		err := tx.QueryRow(ctx, `UPDATE users SET active = coalesce($2, active), administrator = coalesce($3, administrator)
		WHERE user_id = $1 RETURNING active`, id, body.Active, body.Administrator).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) {
			return missingPerson
		}
		if err != nil {
			return err
		}
		var anyAdmin bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE active AND administrator)").Scan(&anyAdmin); err != nil {
			return err
		}
		if !anyAdmin {
			return httpapi.Fail(400, "Keep at least one active administrator.")
		}
		if !active {
			return endAccess(ctx, tx, id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// endAccess ends every way in that an account has just now. Unfinished links to
// providers go with their sessions. The caller has made the account inactive.
func endAccess(ctx context.Context, tx pgx.Tx, id int64) error {
	for _, sql := range []string{
		"UPDATE users SET reset_hash = NULL, reset_until = NULL WHERE user_id = $1",
		"DELETE FROM password_requests WHERE user_id = $1",
		"DELETE FROM sessions WHERE user_id = $1",
		"DELETE FROM api_tokens WHERE user_id = $1",
	} {
		if _, err := tx.Exec(ctx, sql, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resetPassword(w http.ResponseWriter, r *http.Request) error {
	body, err := httpapi.Read[api.PasswordReset](w, r)
	if err != nil {
		return err
	}
	return s.setPassword(w, r, body.Password, body.Token, User{}, "")
}

func (s *Service) changePassword(w http.ResponseWriter, r *http.Request, u User) error {
	body, err := httpapi.Read[api.PasswordChange](w, r)
	if err != nil {
		return err
	}
	return s.setPassword(w, r, body.Password, "", u, body.Current)
}

var (
	errCurrent = httpapi.Invalid(map[string]string{"current": "Enter your current password."})
	errLink    = httpapi.Invalid(map[string]string{"token": "Request a new password link."})
)

// setPassword is for u with their current password, or for whoever has a link.
func (s *Service) setPassword(w http.ResponseWriter, r *http.Request, password, token string, u User, current string) error {
	if n := utf8.RuneCountInString(password); n < minPassword || n > maxPassword {
		return httpapi.Invalid(map[string]string{"password": "Use 12 to 128 characters."})
	}
	ctx, id := r.Context(), u.ID
	change := func(tx pgx.Tx) error {
		if err := passwordsAllowed(ctx, tx); err != nil {
			return err
		}
		var keep []byte
		if id == 0 {
			var err error
			if id, err = linked(ctx, tx, token); err != nil {
				return err
			}
		} else {
			cookie, err := r.Cookie(cookieName)
			if err != nil {
				return errSignIn
			}
			keep = hashSecret(cookie.Value)
			var hash string
			err = tx.QueryRow(ctx, "SELECT password_hash FROM users WHERE user_id = $1 AND active FOR UPDATE", id).Scan(&hash)
			if errors.Is(err, pgx.ErrNoRows) {
				return errSignIn
			}
			if err != nil {
				return err
			}
			if !passwordMatches(current, hash) {
				return errCurrent
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2, reset_hash = NULL, reset_until = NULL WHERE user_id = $1", id, hashPassword(password)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM password_requests WHERE user_id = $1", id); err != nil {
			return err
		}
		return endSessions(ctx, tx, id, keep)
	}
	if u.ID != 0 {
		if err := s.change(w, r, u, current, change); err != nil {
			return err
		}
	} else if err := pgx.BeginFunc(ctx, s.DB, change); err == errLink {
		return s.wrongSecret(w, r, err)
	} else if err != nil {
		return err
	} else if err := s.remember(w, r, id); err != nil {
		// Whoever can't sign in because of a stranger's attempts gets in with a link.
		slog.Error("remember browser", "error", err)
	}
	w.WriteHeader(204)
	return nil
}

func endSessions(ctx context.Context, tx pgx.Tx, id int64, keep []byte) error {
	_, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND token_hash IS DISTINCT FROM $2", id, keep)
	return err
}
