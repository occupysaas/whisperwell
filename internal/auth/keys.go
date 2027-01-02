package auth

import (
	"context"
	"github.com/occupysaas/whisperwell/internal/audit"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// ErrPassword covers every failed password sign-in.
var ErrPassword = httpapi.Fail(http.StatusUnauthorized, "The email address or password is wrong.")

// Check the password before taking a lock. The caller checks the hash again under it.
func (s *Service) checkPassword(w http.ResponseWriter, r *http.Request, email, password string) (User, string, error) {
	ctx := r.Context()
	if err := passwordsAllowed(ctx, s.DB); err != nil {
		return User{}, "", err
	}
	done, err := hashing.enter(ctx)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		return User{}, "", err
	}
	defer done()
	attempt, err := s.try(w, r, email, false)
	if err != nil {
		return User{}, "", err
	}
	var u User
	var hash string
	err = s.DB.QueryRow(ctx, "SELECT "+Columns+", u.password_hash FROM users u WHERE email_matches(u.email, $1) AND u.active", email).Scan(append(u.Fields(), &hash)...)
	if err != nil && err != pgx.ErrNoRows {
		return User{}, "", err
	}
	// Unknown addresses and accounts without passwords take the same work.
	found := hash != ""
	if !found {
		hash = noPassword
	}
	// Older passwords may have up to 1000 characters.
	if len(password) > 4000 || !passwordMatches(password, hash) || !found {
		return User{}, "", ErrPassword
	}
	return u, hash, attempt.right(ctx)
}

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func programForm(key string) bool {
	if len(key) != 32 {
		return false
	}
	for _, c := range key {
		if !strings.ContainsRune(alphabet, c) {
			return false
		}
	}
	return true
}

func newKey(program bool) string {
	if !program {
		return tokenPrefix + newSecret()
	}
	// The phone app has room for 32 letters and digits.
	return newSecret()[:32]
}

// FetchKey signs in one program. The account lock also serializes the limit.
func (s *Service) FetchKey(w http.ResponseWriter, r *http.Request, email, password, name string, browser User) (User, string, error) {
	ctx := r.Context()
	if browser.ID == 0 {
		// Programs cannot use a known browser's password attempts.
		r = r.Clone(ctx)
		r.Header.Del("Cookie")
	}
	u, hash, err := s.checkPassword(w, r, email, password)
	if err != nil {
		return User{}, "", err
	}
	key := newKey(true)
	err = s.Begin(ctx, func(tx pgx.Tx) error {
		if err := passwordsAllowed(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT email FROM users WHERE user_id = $1 AND active
			AND password_hash = $2 AND email_matches(email, $3) FOR UPDATE`, u.ID, hash, email).Scan(&u.Email)
		if err == pgx.ErrNoRows {
			return ErrPassword
		}
		if err != nil {
			return err
		}
		if browser.ID != 0 {
			if browser.ID != u.ID {
				return ErrPassword
			}
			if err := stillIn(ctx, tx, browser); err != nil {
				return err
			}
		}
		return saveProgram(ctx, tx, u.ID, name, key, providerLogin{}, false)
	})
	return u, key, err
}

// The caller holds the account lock.
func saveProgram(ctx context.Context, tx pgx.Tx, id int64, name, key string, login providerLogin, limited bool) error {
	// Keys that ended don't take the place of one that works.
	_, err := tx.Exec(ctx, `DELETE FROM api_tokens t WHERE user_id = $1 AND program AND key_end(t) <= clock_timestamp()`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM api_tokens WHERE id IN (
			SELECT id FROM api_tokens WHERE user_id = $1 AND program
			ORDER BY coalesce(last_used_at, created_at) DESC, id DESC OFFSET 49)`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO api_tokens (user_id, name, token_hash, program, created_at, provider_signed_in_at, group_limited, issuer, subject, sid, started_at)
			VALUES ($1, $2, $3, true, clock_timestamp(), CASE WHEN $4 <> '' THEN clock_timestamp() END, $5,
				nullif($4, ''), nullif($6, ''), nullif($7, ''), CASE WHEN $4 <> '' THEN $8::timestamptz END)`,
		id, name, hashSecret(key), login.issuer, limited, login.subject, login.sid, login.started)
	return err
}

// NewBotKey ends the key that a bot has, and returns its new one. Unlike the keys of
// people's programs it doesn't end by itself. The caller has checked that it's allowed.
func NewBotKey(ctx context.Context, tx pgx.Tx, bot int64) (string, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE user_id = $1", bot); err != nil {
		return "", err
	}
	key := newKey(true) // programs written for Zulip expect 32 letters and digits
	_, err := tx.Exec(ctx, "INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'bot', $2)", bot, hashSecret(key))
	return key, err
}

// ReplaceKey deletes the old hash so that live requests wake up. Keep the
// id so that a person deleting the key from an open page still ends it. replaced is part
// of the same change.
func (s *Service) ReplaceKey(ctx context.Context, u User, replaced func(pgx.Tx) error) (string, error) {
	var key string
	err := s.Begin(ctx, func(tx pgx.Tx) error {
		// A change to provider groups must see either the old row or its replacement.
		if err := lockAdministration(ctx, tx); err != nil {
			return err
		}
		if err := lockActive(ctx, tx, u); err != nil {
			return err
		}
		var id int64
		var name string
		var program, limited bool
		var signedIn, started *time.Time
		var issuer, subject, sid *string
		err := tx.QueryRow(ctx, `DELETE FROM api_tokens t WHERE user_id = $1 AND token_hash = $2
			AND (NOT program OR key_end(t) > clock_timestamp())
			RETURNING id, name, program, provider_signed_in_at, group_limited, issuer, subject, sid, started_at`,
			u.ID, u.key).Scan(&id, &name, &program, &signedIn, &limited, &issuer, &subject, &sid, &started)
		if err == pgx.ErrNoRows {
			return errSignIn
		}
		if err != nil {
			return err
		}
		key = newKey(program || u.BotType != 0)
		_, err = tx.Exec(ctx, `INSERT INTO api_tokens (id, user_id, name, program, token_hash, created_at,
			provider_signed_in_at, group_limited, issuer, subject, sid, started_at)
			OVERRIDING SYSTEM VALUE VALUES ($1, $2, $3, $4, $5, clock_timestamp(), $6, $7, $8, $9, $10, $11)`,
			id, u.ID, name, program, hashSecret(key), signedIn, limited, issuer, subject, sid, started)
		if err == nil {
			err = replaced(tx)
		}
		return err
	})
	return key, err
}

func lockActive(ctx context.Context, tx pgx.Tx, u User) error {
	var id int64
	err := tx.QueryRow(ctx, "SELECT user_id FROM users WHERE user_id = $1 AND active FOR UPDATE", u.ID).Scan(&id)
	if err == pgx.ErrNoRows {
		return errSignIn
	}
	return err
}

func (s *Service) endOthers(w http.ResponseWriter, r *http.Request, u User) error {
	return s.endTokens(w, r, u, 0)
}

func (s *Service) deleteToken(w http.ResponseWriter, r *http.Request, u User) error {
	id := httpapi.ID(r, "tokenId")
	if id <= 0 {
		return errToken
	}
	return s.endTokens(w, r, u, id)
}

var errToken = httpapi.Fail(http.StatusNotFound, "The API token was not found.")

// EndKey ends the key that u used for this request.
func (s *Service) EndKey(ctx context.Context, u User) error {
	return s.Begin(ctx, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, u.ID, "api"); err != nil {
			return err
		}
		if err := lockActive(ctx, tx, u); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE user_id = $1 AND token_hash = $2", u.ID, u.key)
		return err
	})
}

// Take the same lock as replacement before looking up the token by id.
func (s *Service) endTokens(w http.ResponseWriter, r *http.Request, u User, id int64) error {
	ctx := r.Context()
	err := s.Begin(ctx, func(tx pgx.Tx) error {
		if err := lockActive(ctx, tx, u); err != nil {
			return err
		}
		if err := stillIn(ctx, tx, u); err != nil {
			return err
		}
		if id != 0 {
			done, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE id = $1 AND user_id = $2", id, u.ID)
			if err == nil && done.RowsAffected() == 0 {
				return errToken
			}
			return err
		}
		if err := endSessions(ctx, tx, u.ID, u.session); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE user_id = $1", u.ID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
