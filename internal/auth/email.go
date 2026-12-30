package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/mail"
)

// EmailRoutes adds what administrators need for email, and people's language.
func (s *Service) EmailRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /whisperwell/1/email", s.Require(s.emailSettings))
	mux.HandleFunc("POST /whisperwell/1/email/test", s.Require(signedInOnly(s.testEmail)))
	mux.HandleFunc("POST /whisperwell/1/email/password-link", s.Require(signedInOnly(s.emailLink)))
	mux.HandleFunc("POST /whisperwell/1/people/{userId}/invitation", s.Require(signedInOnly(s.emailInvitation)))
	mux.HandleFunc("PUT /whisperwell/1/language", s.Require(s.setLanguage))
}

var errNoEmail = httpapi.Fail(http.StatusConflict, "Email isn't set up.")
var errPasswordsOn = httpapi.Fail(http.StatusConflict, "Passwords are turned on. Send a password link instead.")

func (s *Service) emailSettings(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	var out api.EmailSettings
	out.SignIn = api.EmailSettingsSignInNone
	if s.Mail != nil {
		out = api.EmailSettings{Server: s.Mail.Server(), From: s.Mail.From(), SignIn: api.EmailSettingsSignIn(s.Mail.SignIn())}
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) setLanguage(w http.ResponseWriter, r *http.Request, u User) error {
	language, err := httpapi.Read[string](w, r)
	if err != nil {
		return err
	}
	if !mail.Known(language) {
		return httpapi.Fail(http.StatusBadRequest, "Send a language such as en or pt-BR.")
	}
	if _, err := s.DB.Exec(r.Context(), "UPDATE users SET language = $2 WHERE user_id = $1", u.ID, language); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) language(r *http.Request, u User) (language string, err error) {
	err = s.DB.QueryRow(r.Context(), "SELECT coalesce(language, '') FROM users WHERE user_id = $1", u.ID).Scan(&language)
	return language, err
}

// send answers with what the mail server said, which only administrators see.
func (s *Service) send(w http.ResponseWriter, r *http.Request, m mail.Message) error {
	if err := s.Mail.Send(r.Context(), m); err != nil {
		return httpapi.Fail(http.StatusBadGateway, err.Error())
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Tell sends a message without waiting for it. Without email it does nothing.
func (s *Service) Tell(m mail.Message) {
	if s.Mail == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.Mail.Send(ctx, m); err != nil {
			slog.Error("send an email", "message", m.Text.Key, "error", err)
		}
	}()
}

func (s *Service) testEmail(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	if s.Mail == nil {
		return errNoEmail
	}
	language, err := s.language(r, u)
	if err != nil {
		return err
	}
	return s.send(w, r, mail.Message{To: u.Email, Language: language, Text: mail.Phrase{Key: "email.testText"}})
}

// emailLink sends a password link that was just made. The database has only its
// hash, so the administrator's page sends it along.
func (s *Service) emailLink(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	body, err := httpapi.Read[api.PasswordLink](w, r)
	if err != nil {
		return err
	}
	if s.Mail == nil {
		return errNoEmail
	}
	mine, err := s.language(r, u)
	if err != nil {
		return err
	}
	m := mail.Message{
		Text:   mail.Phrase{Key: "email.link", Values: map[string]string{"actor": u.DisplayName}},
		Button: mail.Phrase{Key: "password.set"},
		Link:   s.Origin(r) + "/password#" + body.Token,
		Note:   mail.Phrase{Key: "email.linkNote"},
	}
	err = s.DB.QueryRow(r.Context(), `SELECT email::text, coalesce(language, $2) FROM users
		WHERE active AND reset_hash = $1 AND reset_until > clock_timestamp()`,
		hashSecret(body.Token), mine).Scan(&m.To, &m.Language)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Fail(http.StatusNotFound, "The password link was not found.")
	}
	if err != nil {
		return err
	}
	return s.send(w, r, m)
}

// emailInvitation tells someone that they have an account, and where to sign
// in. It is for servers without passwords: with them, the password link is the
// invitation. The email has no secret, so it can be sent again and nothing is
// stored.
func (s *Service) emailInvitation(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	if s.Mail == nil {
		return errNoEmail
	}
	mine, err := s.language(r, u)
	if err != nil {
		return err
	}
	ctx, site := r.Context(), s.Origin(r)
	m := mail.Message{
		Text:   mail.Phrase{Key: "email.invitation", Values: map[string]string{"actor": u.DisplayName}},
		Button: mail.Phrase{Key: "signIn.submit"},
		Link:   site + "/sign-in",
		Note:   mail.Phrase{Key: "email.why", Values: map[string]string{"site": site}},
	}
	err = s.Administer(ctx, u, func(tx pgx.Tx, _ User) error {
		if err := passwordsAllowed(ctx, tx); err == nil {
			return errPasswordsOn
		} else if err != errNoPasswords {
			return err
		}
		err := tx.QueryRow(ctx, "SELECT email::text, coalesce(language, $2) FROM users WHERE user_id = $1 AND active",
			httpapi.ID(r, "userId"), mine).Scan(&m.To, &m.Language)
		if errors.Is(err, pgx.ErrNoRows) {
			return missingPerson
		}
		return err
	})
	if err != nil {
		return err
	}
	return s.send(w, r, m)
}
