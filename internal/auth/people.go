package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

func (s *Service) PeopleRoutes(mux *http.ServeMux) {
	const people = "/whisperwell/1/people"
	mux.HandleFunc("GET "+people, s.Require(s.listPeople))
	mux.HandleFunc("POST "+people, s.Require(signedInOnly(s.createPerson)))
	mux.HandleFunc("POST "+people+"/{userId}/link", s.Require(signedInOnly(s.passwordLink)))
	mux.HandleFunc("PUT /whisperwell/1/password", s.Require(signedInOnly(s.changePassword)))
	mux.HandleFunc("POST /whisperwell/1/password", httpapi.Handle(s.resetPassword))
	mux.HandleFunc("POST /whisperwell/1/password/forgotten", httpapi.Handle(s.forgottenPassword))
}

var missingPerson = httpapi.Fail(404, "The person was not found.")

func (s *Service) listPeople(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	switch active := r.URL.Query().Get("active"); active {
	case "":
		return s.PeoplePage(w, r, u, "true")
	case "true", "false":
		return s.PeoplePage(w, r, u, "u.active = $1::boolean", active == "true")
	}
	return httpapi.Fail(http.StatusBadRequest, "active is true or false.")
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
	from := fmt.Sprintf(` FROM users u WHERE (%s) AND EXISTS (SELECT FROM users v WHERE v.user_id = $%d AND v.administrator AND v.active) AND u.bot_type IS NULL
		AND (strpos(lower(u.display_name), lower($%d)) > 0 OR strpos(u.email::text, lower($%d)) > 0)`, where, n+1, n+2, n+2)
	args = append(args, viewer.ID, q.Get("query"))
	out := api.PeoplePage{StartAt: start, MaxResults: size}
	if err := s.DB.QueryRow(r.Context(), "SELECT count(*)"+from, args...).Scan(&out.Total); err != nil {
		return err
	}
	rows, err := s.DB.Query(r.Context(), "SELECT "+Columns+", ARRAY(SELECT l.issuer FROM oidc_links l WHERE l.user_id = u.user_id ORDER BY l.issuer)"+from+
		fmt.Sprintf(" ORDER BY lower(u.display_name), u.user_id LIMIT $%d OFFSET $%d", n+3, n+4), append(args, size, start)...)
	if err != nil {
		return err
	}
	out.Values, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Person, error) {
		var v User
		var issuers []string
		err := row.Scan(append(v.Fields(), &issuers)...)
		return api.Person{User: v.API(viewer), Role: int(v.Role), Providers: s.openID.namesOf(issuers)}, err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, 200, out)
	return nil
}

func (s *Service) createPerson(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	in, err := httpapi.Read[api.Invitation](w, r)
	if err != nil {
		return err
	}
	role := Member
	if in.Role != nil {
		role = Role(*in.Role)
	}
	if !role.Valid() {
		return httpapi.Invalid(map[string]string{"role": "Choose a role."})
	}
	name, problem := CheckName(in.Name)
	if problem != "" {
		return httpapi.Invalid(map[string]string{"name": problem})
	}
	email := strings.TrimSpace(in.Email)
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return httpapi.Invalid(map[string]string{"email": "Enter a valid email address."})
	}
	ctx := r.Context()
	token := newSecret()
	err = s.Administer(ctx, u, func(tx pgx.Tx, u User) error {
		if role == Owner && u.Role != Owner {
			return ErrOwnerOnly
		}
		id, err := CreateUser(ctx, tx, email, name, "", role)
		if err != nil {
			return err
		}
		if err := passwordsAllowed(ctx, tx); err == errNoPasswords {
			token = "" // the account is all they need
			return nil
		} else if err != nil {
			return err
		}
		return issueLink(ctx, tx, id, token)
	})
	if err == ErrEmailTaken {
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
	err := s.Administer(r.Context(), u, func(tx pgx.Tx, u User) error {
		if err := passwordsAllowed(r.Context(), tx); err != nil {
			return err
		}
		if person, err := touch(r.Context(), tx, u, httpapi.ID(r, "userId")); err != nil {
			return err
		} else if !u.MayEnter(person) {
			return errMorePermissions
		}
		return issueLink(r.Context(), tx, httpapi.ID(r, "userId"), token)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, 200, api.PasswordLink{Token: token})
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
	if !GoodPassword(password) {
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
