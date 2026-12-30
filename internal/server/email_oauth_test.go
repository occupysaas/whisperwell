package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

// withSender answers on the same database with the mail sender given.
func withSender(s *site, sender *mail.Sender) {
	s.t.Helper()
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Mail: sender})
	if err != nil {
		s.t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	s.t.Cleanup(srv.Close)
	s.url = srv.URL
}

func TestEmailSignIn(t *testing.T) {
	t.Parallel()
	const emailPath = "/whisperwell/1/email"
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	equal(t, "without email", ada.want(200, "GET", emailPath, "").at("signIn"), "none")
	smtp := mailtest.New(t)
	sender, err := mail.New(mail.Config{Addr: smtp.Addr, From: "whisperwell@example.com", TLS: "off"}, mailSite)
	if err != nil {
		t.Fatal(err)
	}
	withSender(s, sender)
	equal(t, "no sign-in", ada.want(200, "GET", emailPath, "").at("signIn"), "none")
	sender, err = mail.New(mail.Config{Addr: smtp.Addr, From: "whisperwell@example.com", TLS: "off", Username: "mailer@example.com", Password: "pw"}, mailSite)
	if err != nil {
		t.Fatal(err)
	}
	withSender(s, sender)
	equal(t, "password", ada.want(200, "GET", emailPath, "").at("signIn"), "password")
	tokens := mailtest.NewTokens(t)
	sender, err = mail.New(mail.Config{
		Addr: smtp.Addr, From: "whisperwell@example.com", TLS: "off", Username: "mailer@example.com",
		OAuth: mail.OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"},
	}, mailSite)
	if err != nil {
		t.Fatal(err)
	}
	withSender(s, sender)
	equal(t, "oauth", ada.want(200, "GET", emailPath, "").at("signIn"), "oauth")
}

func TestEmailTestMessageWithOAuth(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	smtp := mailtest.New(t)
	smtp.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	build := func() *mail.Sender {
		t.Helper()
		sender, err := mail.New(mail.Config{
			Addr: smtp.Addr, From: "whisperwell@example.com", TLS: "off", Username: "mailer@example.com",
			OAuth: mail.OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"},
		}, mailSite)
		if err != nil {
			t.Fatal(err)
		}
		return sender
	}
	withSender(s, build())
	ada.want(204, "POST", "/whisperwell/1/email/test", "")
	if len(smtp.Messages()) != 1 || smtp.Messages()[0].To != "ada@example.com" || len(tokens.Requests()) != 1 {
		t.Fatalf("%d messages, %d tokens asked for", len(smtp.Messages()), len(tokens.Requests()))
	}

	// The token endpoint refuses: the administrator sees what it said, and no secret.
	tokens.Refuse("invalid_client")
	withSender(s, build())
	answer := ada.want(http.StatusBadGateway, "POST", "/whisperwell/1/email/test", "")
	text := answer.at("errorMessages", 0).(string)
	if !strings.Contains(text, "invalid_client") || strings.Contains(text, "s3cr3t") {
		t.Errorf("the answer is %q", text)
	}

	// The mail server refuses a fresh token too: the answer says so.
	tokens.Refuse("")
	smtp.OAuth("mailer@example.com", "token-99")
	withSender(s, build())
	answer = ada.want(http.StatusBadGateway, "POST", "/whisperwell/1/email/test", "")
	if text := answer.at("errorMessages", 0).(string); !strings.Contains(text, "refused the token") || strings.Contains(text, "s3cr3t") {
		t.Errorf("the answer is %q", text)
	}
	if len(smtp.Messages()) != 1 {
		t.Errorf("the server got %d messages", len(smtp.Messages()))
	}
}
