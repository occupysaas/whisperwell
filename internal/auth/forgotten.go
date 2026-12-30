package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/mail"
)

const (
	// forgottenLife is how long a link that someone asked for works.
	forgottenLife = time.Hour
	// forgottenPause is the time between two of these emails to one account.
	forgottenPause = 5 * time.Minute
	// maxForgottenHere is for one address from one network, and
	// maxForgottenNetwork for all addresses from it, within attemptWindow.
	maxForgottenHere    = 5
	maxForgottenNetwork = 20
	// mostForgotten is how many of these emails wait or are being sent, and
	// forgottenSenders how many are sent at the same time.
	mostForgotten    = 100
	forgottenSenders = 4
)

// forgottenPassword sends a link to whoever forgot their password. The answer is
// the same for every address, and comes before anyone looks for the account.
func (s *Service) forgottenPassword(w http.ResponseWriter, r *http.Request) error {
	body, err := httpapi.Read[api.ForgottenPassword](w, r)
	if err != nil {
		return err
	}
	if s.Mail == nil {
		return errNoEmail
	}
	if err := passwordsAllowed(r.Context(), s.DB); err != nil {
		return err
	}
	email := strings.TrimSpace(body.Email)
	if a, err := netmail.ParseAddress(email); err != nil || a.Address != email {
		return httpapi.Invalid(map[string]string{"email": "Enter a valid email address."})
	}
	// A place comes first: a request that is dropped mustn't use up anyone's tries.
	select {
	case s.waiting <- struct{}{}:
	default:
		slog.Warn("too many people asked for a link at the same time, so a request was dropped")
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	// The network comes first too. Once it is full, new addresses add no more counts.
	network := s.network(r)
	counters := []counter{count(maxForgottenHere, "forgotten here", strings.ToLower(email), network)}
	if network != "" {
		counters = append([]counter{count(maxForgottenNetwork, "forgotten network", network)}, counters...)
	}
	if err := s.take(w, r, counters, 0, network); err != nil {
		<-s.waiting
		return err
	}
	language := ""
	if body.Language != nil {
		language = *body.Language
	}
	site := s.Origin(r)
	s.later(func(ctx context.Context) {
		if err := s.SendForgotten(ctx, email, language, site); err != nil {
			slog.Error("send a link for a forgotten password", "error", err)
		}
	})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// later runs send after the answer. The caller has taken a place in waiting.
func (s *Service) later(send func(context.Context)) {
	go func() {
		defer func() { <-s.waiting }()
		s.sending <- struct{}{}
		defer func() { <-s.sending }()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		send(ctx)
	}()
}

// SendForgotten sends a link to set a new password to the account with this
// address, or says that it has no password. Without an active account, or soon
// after the last such email, it does nothing. language is for someone who hasn't
// chosen one, and site is the site's address.
func (s *Service) SendForgotten(ctx context.Context, email, language, site string) error {
	if !mail.Known(language) {
		language = ""
	}
	token := newSecret()
	var m *mail.Message
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		m = nil
		if err := passwordsAllowed(ctx, tx); err != nil {
			return err
		}
		if err := forgetAttempts(ctx, tx); err != nil {
			return err
		}
		var id int64
		var to, chosen string
		var elsewhere bool
		// The lock lets one request at a time look for the last email.
		err := tx.QueryRow(ctx, `SELECT user_id, email::text, coalesce(language, $2),
				password_hash = '' AND EXISTS (SELECT FROM oidc_links l WHERE l.user_id = u.user_id)
			FROM users u WHERE email_matches(email, $1) AND active AND bot_type IS NULL FOR UPDATE OF u`, email, language).Scan(&id, &to, &chosen, &elsewhere)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM password_requests WHERE hash IN (SELECT hash FROM password_requests
			WHERE created_at <= clock_timestamp() - $1::interval FOR UPDATE SKIP LOCKED)`, forgottenLife); err != nil {
			return err
		}
		// For someone who only uses a provider this remembers the email too. Nobody
		// ever gets to know that link.
		added, err := tx.Exec(ctx, `INSERT INTO password_requests (hash, user_id) SELECT $1, $2
			WHERE NOT EXISTS (SELECT FROM password_requests WHERE user_id = $2 AND created_at > clock_timestamp() - $3::interval)`,
			hashSecret(token), id, forgottenPause)
		if err != nil || added.RowsAffected() == 0 {
			return err
		}
		m = &mail.Message{To: to, Language: chosen,
			Text:   mail.Phrase{Key: "email.forgotten"},
			Button: mail.Phrase{Key: "password.set"},
			Link:   site + "/password#" + token,
			Note:   mail.Phrase{Key: "email.forgottenNote"},
		}
		if elsewhere {
			m.Text, m.Note = mail.Phrase{Key: "email.noPassword"}, mail.Phrase{Key: "email.noPasswordNote"}
			m.Button, m.Link = mail.Phrase{Key: "signIn.submit"}, site+"/sign-in"
		}
		return nil
	})
	if err == errNoPasswords {
		return nil // turned off meanwhile
	}
	if err != nil || m == nil {
		return err
	}
	if err := s.Mail.Send(ctx, *m); err != nil {
		// Nothing arrived, so the next request doesn't have to wait.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, undone := s.DB.Exec(ctx, "DELETE FROM password_requests WHERE hash = $1", hashSecret(token))
		return errors.Join(err, undone)
	}
	return nil
}

// linked finds and locks the account that a link to set a password belongs to,
// from an administrator or for a forgotten password. The link ends with tx.
func linked(ctx context.Context, tx pgx.Tx, token string) (id int64, err error) {
	hash := hashSecret(token)
	err = tx.QueryRow(ctx, "SELECT user_id FROM users WHERE active AND reset_hash = $1 AND reset_until > clock_timestamp() FOR UPDATE", hash).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err
	}
	// Lock the account first, as everything else does. Then only one of two
	// people with the same link still finds it.
	err = tx.QueryRow(ctx, `SELECT user_id FROM users WHERE active
		AND user_id = (SELECT user_id FROM password_requests WHERE hash = $1) FOR UPDATE`, hash).Scan(&id)
	if err == nil {
		err = tx.QueryRow(ctx, `DELETE FROM password_requests WHERE hash = $1 AND user_id = $2
			AND created_at > clock_timestamp() - $3::interval RETURNING user_id`, hash, id, forgottenLife).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errLink
	}
	return id, err
}
