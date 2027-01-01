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
	mux.HandleFunc("DELETE /whisperwell/1/tokens", s.Require(signedInOnly(s.endOthers)))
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
	user, hash, err := s.checkPassword(w, r, strings.TrimSpace(details.Email), details.Password)
	if err != nil {
		return err
	}
	err = s.startSession(w, r, providerLogin{}, func(tx pgx.Tx) (int64, time.Duration, error) {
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
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, login providerLogin, identify func(pgx.Tx) (int64, time.Duration, error)) error {
	ctx := r.Context()
	secret := newSecret()
	var life time.Duration
	err := s.Begin(ctx, func(tx pgx.Tx) error {
		if login.issuer != "" {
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
		batch.Queue(`INSERT INTO sessions (token_hash, user_id, expires_at, issuer, subject, sid, started_at)
			VALUES ($1, $2, $3, nullif($4, ''), nullif($5, ''), nullif($6, ''), CASE WHEN $4 <> '' THEN $7::timestamptz END)`,
			hashSecret(secret), id, time.Now().Add(life), login.issuer, login.subject, login.sid, login.started)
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
		if meant := r.Header.Get(personHeader); meant != "" {
			var other bool
			if err := s.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM sessions WHERE token_hash = $1 AND user_id::text <> $2)", hashSecret(cookie.Value), meant).Scan(&other); err != nil {
				return err
			}
			if other {
				return errSignIn
			}
		}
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
	rows, err := s.DB.Query(r.Context(), `SELECT id::text, name, created_at, last_used_at, program FROM api_tokens t
        WHERE user_id = $1 AND (NOT program OR key_end(t) > clock_timestamp()) ORDER BY id DESC`, u.ID)
	if err != nil {
		return err
	}
	tokens, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (t api.ApiToken, err error) {
		err = row.Scan(&t.Id, &t.Name, &t.Created, &t.LastUsed, &t.Program)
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
	created := api.CreatedApiToken{Name: name, Token: newKey(false)}
	ctx := r.Context()
	current := ""
	if details.Current != nil {
		current = *details.Current
	}
	err = s.change(w, r, u, current, func(tx pgx.Tx) error {
		var proof *string
		if current != "" {
			proof = &current
		}
		hasPassword, err := confirm(ctx, tx, u.ID, u.session, proof)
		if err != nil {
			return err
		}
		var recent bool
		err = tx.QueryRow(ctx, `SELECT coalesce(issuer IS NOT NULL AND signed_in_at > clock_timestamp() - interval '10 minutes', false)
			FROM sessions WHERE user_id = $1 AND token_hash = $2 AND expires_at > clock_timestamp() FOR SHARE`, u.ID, u.session).Scan(&recent)
		if err == pgx.ErrNoRows {
			return errSignIn
		}
		if err != nil {
			return err
		}
		if !recent && (!hasPassword || proof == nil) {
			return errCurrent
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
