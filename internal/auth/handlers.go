package auth

import (
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// Routes adds the sign-in, token and current-user operations.
func (s *Service) Routes(mux *http.ServeMux) {
	s.waiting, s.sending = make(chan struct{}, mostForgotten), make(chan struct{}, forgottenSenders)
	mux.HandleFunc("GET /whisperwell/1/session", httpapi.Handle(s.getSession))
	mux.HandleFunc("POST /whisperwell/1/session", httpapi.Handle(s.signIn))
	mux.HandleFunc("DELETE /whisperwell/1/session", httpapi.Handle(s.signOut))
	mux.HandleFunc("GET /whisperwell/1/me", s.Require(func(w http.ResponseWriter, _ *http.Request, u User) error {
		httpapi.JSON(w, http.StatusOK, u.API(u))
		return nil
	}))
	mux.HandleFunc("GET /whisperwell/1/tokens", s.Require(signedInOnly(s.listTokens)))
	mux.HandleFunc("POST /whisperwell/1/tokens", s.Require(signedInOnly(s.createToken)))
	mux.HandleFunc("DELETE /whisperwell/1/tokens/{tokenId}", s.Require(signedInOnly(s.deleteToken)))
}

func (s *Service) session(w http.ResponseWriter, r *http.Request, u User) error {
	language, err := s.language(r, u)
	if err != nil {
		return err
	}
	user, role, email := u.API(u), int(u.Role), s.Mail != nil
	httpapi.JSON(w, http.StatusOK, api.Session{SignedIn: true, Administrator: u.Administrator(), Role: &role, User: &user, Language: &language, Email: &email})
	return nil
}

func (s *Service) getSession(w http.ResponseWriter, r *http.Request) error {
	user, ok, err := s.user(r)
	if err != nil {
		return err
	}
	if !ok {
		httpapi.JSON(w, http.StatusOK, api.Session{})
		return nil
	}
	return s.session(w, r, user)
}

func (s *Service) signIn(w http.ResponseWriter, r *http.Request) error {
	details, err := httpapi.Read[api.SignInDetails](w, r)
	if err != nil {
		return err
	}
	// Before the password is checked, so that the answer doesn't say if it was right.
	if err := passwordsAllowed(r.Context(), s.DB); err != nil {
		return err
	}
	email := strings.TrimSpace(details.Email)
	attempt, err := s.try(w, r, email, false)
	if err != nil {
		return err
	}
	user, found, err := s.one(r.Context(), "SELECT "+Columns+" FROM users u WHERE email_matches(u.email, $1) AND u.active", email)
	if err != nil {
		return err
	}
	hash := noPassword
	if found {
		if err := s.DB.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE user_id = $1", user.ID).Scan(&hash); err != nil {
			return err
		}
	}
	// Invited accounts have no password yet. Do the same work as for an unknown address.
	if hash == "" {
		hash, found = noPassword, false
	}
	// Older accounts could set passwords of up to 1000 characters.
	if len(details.Password) > 4*1000 || !passwordMatches(details.Password, hash) || !found {
		return httpapi.Fail(http.StatusUnauthorized, "The email address or password is wrong.")
	}
	if err := attempt.right(r.Context()); err != nil {
		return err
	}

	err = s.startSession(w, r, "", func(tx pgx.Tx) (int64, time.Duration, error) {
		if err := passwordsAllowed(r.Context(), tx); err != nil {
			return 0, 0, err
		}
		// Recheck the hash under lock in case a reset raced sign-in.
		var id int64
		err := tx.QueryRow(r.Context(), "SELECT user_id FROM users WHERE user_id = $1 AND active AND password_hash = $2 FOR SHARE", user.ID, hash).Scan(&id)
		if err == pgx.ErrNoRows {
			return 0, 0, errSignIn
		}
		return id, sessionLife, err
	})
	if err != nil {
		return err
	}
	if err := s.remember(w, r, user.ID); err != nil {
		slog.Error("remember browser", "error", err)
	}
	return s.session(w, r, user)
}

// identify locks an active account until its session is saved, and says how long
// that may last. It can run again after a deadlock. issuer is empty after
// signing in with a password.
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, issuer string, identify func(pgx.Tx) (int64, time.Duration, error)) error {
	ctx := r.Context()
	secret := newSecret()
	var life time.Duration
	err := s.Begin(ctx, func(tx pgx.Tx) error {
		if issuer != "" {
			if err := audit.Record(ctx, tx, 0, "provider"); err != nil {
				return err
			}
		}
		id, lasts, err := identify(tx)
		if err != nil {
			return err
		}
		life = lasts
		batch := &pgx.Batch{}
		batch.Queue("DELETE FROM sessions WHERE expires_at < now()")
		batch.Queue("INSERT INTO sessions (token_hash, user_id, expires_at, issuer) VALUES ($1, $2, $3, nullif($4, ''))", hashSecret(secret), id, time.Now().Add(life), issuer)
		return tx.SendBatch(ctx, batch).Close()
	})
	if err != nil {
		return err
	}
	s.setCookie(w, r, secret, int(life.Seconds()))
	return nil
}

func (s *Service) signOut(w http.ResponseWriter, r *http.Request) error {
	var issuer string
	if cookie, err := r.Cookie(cookieName); err == nil {
		err := s.DB.QueryRow(r.Context(), "DELETE FROM sessions WHERE token_hash = $1 RETURNING coalesce(issuer, '')", hashSecret(cookie.Value)).Scan(&issuer)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
	}
	s.setCookie(w, r, "", -1)
	if address := s.openID.signOutAddress(w, issuer); address != "" {
		httpapi.JSON(w, http.StatusOK, api.SignedOut{Url: address})
		return nil
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, s.cookie(r, cookieName, value, maxAge))
}

func (s *Service) cookie(r *http.Request, name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.Origin(r), "https://"),
	}
}

// signedInOnly refuses API tokens, so a leaked token can't make more tokens.
func signedInOnly(h func(http.ResponseWriter, *http.Request, User) error) func(http.ResponseWriter, *http.Request, User) error {
	return func(w http.ResponseWriter, r *http.Request, u User) error {
		if r.Header.Get("Authorization") != "" {
			return httpapi.Fail(http.StatusForbidden, "Sign in through the web app to do this.")
		}
		return h(w, r, u)
	}
}

func (s *Service) listTokens(w http.ResponseWriter, r *http.Request, u User) error {
	rows, err := s.DB.Query(r.Context(), "SELECT id::text, name, created_at, last_used_at FROM api_tokens WHERE user_id = $1 ORDER BY id DESC", u.ID)
	if err != nil {
		return err
	}
	tokens, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (t api.ApiToken, err error) {
		err = row.Scan(&t.Id, &t.Name, &t.Created, &t.LastUsed)
		return t, err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, tokens)
	return nil
}

func (s *Service) createToken(w http.ResponseWriter, r *http.Request, u User) error {
	details, err := httpapi.Read[api.NewApiToken](w, r)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(details.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return httpapi.Invalid(map[string]string{"name": "Enter a name of up to 100 characters."})
	}
	created := api.CreatedApiToken{Name: name, Token: tokenPrefix + newSecret()}
	ctx := r.Context()
	err = s.Begin(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT FROM users WHERE user_id = $1 FOR SHARE", u.ID); err != nil {
			return err
		}
		if err := stillIn(ctx, tx, u); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, $2, $3) RETURNING id::text",
			u.ID, name, hashSecret(created.Token)).Scan(&created.Id)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, created)
	return nil
}

func (s *Service) deleteToken(w http.ResponseWriter, r *http.Request, u User) error {
	done, err := s.DB.Exec(r.Context(), "DELETE FROM api_tokens WHERE id = $1 AND user_id = $2", httpapi.ID(r, "tokenId"), u.ID)
	if err != nil {
		return err
	}
	if done.RowsAffected() == 0 {
		return httpapi.Fail(http.StatusNotFound, "The API token was not found.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
