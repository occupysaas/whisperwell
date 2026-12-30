package mail

import (
	"errors"
	"log/slog"
	"net/smtp"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

// oauthSender builds a sender that signs in to the mail server with OAuth.
func oauthSender(t *testing.T, addr string, o OAuth) *Sender {
	t.Helper()
	s, err := New(Config{Addr: addr, From: "whisperwell@example.com", TLS: "off", Username: "mailer@example.com", OAuth: o}, "https://whisperwell.example.com")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOAuthSettings(t *testing.T) {
	t.Parallel()
	good := Config{
		Addr: "smtp.example.com:587", From: "whisperwell@example.com", Username: "mailer@example.com",
		OAuth: OAuth{TokenURL: "https://login.example.com/oauth/token", ClientID: "whisperwell", ClientSecret: "s3cr3t"},
	}
	tests := []struct {
		name, want string
		change     func(*Config)
	}{
		{"password too", "WHISPERWELL_SMTP_PASSWORD", func(c *Config) { c.Password = "pw" }},
		{"no username", "WHISPERWELL_SMTP_USERNAME", func(c *Config) { c.Username = "" }},
		{"no token url", "WHISPERWELL_SMTP_OAUTH_TOKEN_URL", func(c *Config) { c.OAuth.TokenURL = "" }},
		{"no client id", "WHISPERWELL_SMTP_OAUTH_CLIENT_ID", func(c *Config) { c.OAuth.ClientID = "" }},
		{"no client secret", "WHISPERWELL_SMTP_OAUTH_CLIENT_SECRET", func(c *Config) { c.OAuth.ClientSecret = "" }},
		{"plain http elsewhere", "https", func(c *Config) { c.OAuth.TokenURL = "http://login.example.com/oauth/token" }},
		{"other scheme", "https", func(c *Config) { c.OAuth.TokenURL = "ftp://login.example.com/oauth/token" }},
		{"no host", "https", func(c *Config) { c.OAuth.TokenURL = "https://" }},
		{"not a URL", "https", func(c *Config) { c.OAuth.TokenURL = "://bad" }},
		{"no address", "WHISPERWELL_SMTP_ADDR", func(c *Config) { c.Addr = "" }},
		{"scopes only", "WHISPERWELL_SMTP_OAUTH_TOKEN_URL", func(c *Config) { c.OAuth = OAuth{Scopes: []string{"mail"}} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := good
			tt.change(&c)
			if _, err := New(c, "https://whisperwell.example.com"); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("New = %v, want an error about %s", err, tt.want)
			}
		})
	}
	for _, url := range []string{"https://login.example.com/oauth/token", "http://127.0.0.1:8080/token", "http://localhost:8080/token", "http://[::1]:8080/token"} {
		c := good
		c.OAuth.TokenURL = url
		if _, err := New(c, "https://whisperwell.example.com"); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
	c := good
	c.OAuth.RefreshToken = "refresh-1"
	c.OAuth.Scopes = []string{"mail"}
	if _, err := New(c, "https://whisperwell.example.com"); err != nil {
		t.Error(err)
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()
	none, err := New(Config{Addr: "smtp.example.com:587", From: "whisperwell@example.com"}, "https://whisperwell.example.com")
	if err != nil {
		t.Fatal(err)
	}
	password, err := New(Config{Addr: "smtp.example.com:587", From: "whisperwell@example.com", Username: "mailer@example.com", Password: "pw"}, "https://whisperwell.example.com")
	if err != nil {
		t.Fatal(err)
	}
	oauth := oauthSender(t, "smtp.example.com:587", OAuth{TokenURL: "https://login.example.com/oauth/token", ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	for _, tt := range []struct {
		name string
		s    *Sender
		want string
	}{
		{"none", none, "none"}, {"password", password, "password"}, {"oauth", oauth, "oauth"},
	} {
		if got := tt.s.SignIn(); got != tt.want {
			t.Errorf("%s: SignIn = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOAuthClientCredentials(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t", Scopes: []string{"send", "mail"}})
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
		t.Fatal(err)
	}
	if len(smtpServer.Messages()) != 1 {
		t.Fatalf("the server got %d messages", len(smtpServer.Messages()))
	}
	got := tokens.Requests()
	if len(got) != 1 || got[0].Grant != "client_credentials" || got[0].ClientID != "whisperwell" || got[0].ClientSecret != "s3cr3t" || got[0].Scope != "send mail" {
		t.Errorf("the token endpoint got %+v", got)
	}
}

func TestOAuthRefreshToken(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t", RefreshToken: "refresh-1"})
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
		t.Fatal(err)
	}
	got := tokens.Requests()
	if len(got) != 1 || got[0].Grant != "refresh_token" || got[0].RefreshToken != "refresh-1" || got[0].ClientID != "whisperwell" || got[0].ClientSecret != "s3cr3t" {
		t.Errorf("the token endpoint got %+v", got)
	}
}

func TestOAuthTokenReused(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	for range 2 {
		if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(smtpServer.Messages()) != 2 || len(tokens.Requests()) != 1 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestOAuthTokenRenewed(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1", "token-2")
	tokens := mailtest.NewTokens(t)
	tokens.SetExpiresIn(5) // about to end: the next message needs a new token
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	for range 2 {
		if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(smtpServer.Messages()) != 2 || len(tokens.Requests()) != 2 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestOAuthRefusedOnce(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-2") // the first token is refused
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
		t.Fatal(err)
	}
	if len(smtpServer.Messages()) != 1 || len(tokens.Requests()) != 2 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestOAuthRefusedTwice(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-99") // no token is taken
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !errors.Is(err, ErrLater) || !strings.Contains(err.Error(), "refused the token") || !strings.Contains(err.Error(), "535") {
		t.Errorf("Send = %v, want ErrLater about a refused token", err)
	}
	if len(smtpServer.Messages()) != 0 || len(tokens.Requests()) != 2 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestOAuthTokenEndpointDown(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	tokens.Close()
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !errors.Is(err, ErrLater) || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("Send = %v, want ErrLater about the token endpoint", err)
	}
	if len(smtpServer.Messages()) != 0 {
		t.Error("a message was sent")
	}
}

func TestOAuthTokenEndpointFails(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	tokens.Fail(500)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !errors.Is(err, ErrLater) || !strings.Contains(err.Error(), "500") {
		t.Errorf("Send = %v, want ErrLater about the token endpoint", err)
	}
}

func TestOAuthTokenEndpointRefuses(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	tokens.Refuse("invalid_client")
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !errors.Is(err, ErrLater) || !strings.Contains(err.Error(), "invalid_client") {
		t.Errorf("Send = %v, want ErrLater about invalid_client", err)
	}
	for _, secret := range []string{"s3cr3t", "refresh-1"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error has a secret: %v", err)
		}
	}
}

// lockedBuffer is a log sink that several goroutines can write to.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Not parallel: it changes the default logger for a while.
func TestOAuthReplacedRefreshToken(t *testing.T) {
	old := slog.Default()
	var logs lockedBuffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	smtpServer := mailtest.New(t)
	smtpServer.OAuth("mailer@example.com", "token-1", "token-2", "token-3")
	tokens := mailtest.NewTokens(t)
	tokens.SetExpiresIn(5)
	tokens.ReplaceRefresh("refresh-2")
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t", RefreshToken: "refresh-1"})
	for range 3 {
		if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
			t.Fatal(err)
		}
	}
	got := tokens.Requests()
	if len(got) != 3 || got[0].RefreshToken != "refresh-1" || got[1].RefreshToken != "refresh-2" || got[2].RefreshToken != "refresh-2" {
		t.Errorf("the token endpoint got %+v", got)
	}
	text := logs.String()
	if strings.Count(text, "is out of date") != 1 {
		t.Errorf("the log said it %d times: %s", strings.Count(text, "is out of date"), text)
	}
	for _, secret := range []string{"refresh-1", "refresh-2", "s3cr3t"} {
		if strings.Contains(text, secret) {
			t.Errorf("the log has a secret: %s", text)
		}
	}
}

func TestOAuthSignInStart(t *testing.T) {
	t.Parallel()
	a := &oauthSignIn{user: "mailer@example.com", token: "tok"}
	info := &smtp.ServerInfo{Name: "smtp.example.com", TLS: true, Auth: []string{"PLAIN"}}
	if _, _, err := a.Start(info); err == nil || !strings.Contains(err.Error(), "neither OAUTHBEARER nor XOAUTH2") {
		t.Errorf("Start without the mechanisms = %v", err)
	}
	info = &smtp.ServerInfo{Name: "smtp.example.com", TLS: false, Auth: []string{"OAUTHBEARER"}}
	if _, _, err := a.Start(info); err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Errorf("Start without TLS = %v", err)
	}
	info.TLS = true
	mech, msg, err := a.Start(info)
	if err != nil || mech != "OAUTHBEARER" || string(msg) != "n,a=mailer@example.com,\x01auth=Bearer tok\x01\x01" {
		t.Errorf("Start = %q, %q, %v", mech, msg, err)
	}
	if answer, err := a.Next([]byte("invalid_token\x01"), true); err != nil || string(answer) != "\x01" {
		t.Errorf("Next after a challenge = %q, %v", answer, err)
	}
	if answer, err := a.Next([]byte("ok"), false); err != nil || answer != nil {
		t.Errorf("Next at the end = %q, %v", answer, err)
	}
	// OAUTHBEARER first, also when the server offers both.
	info = &smtp.ServerInfo{Name: "smtp.example.com", TLS: true, Auth: []string{"XOAUTH2", "OAUTHBEARER"}}
	if mech, _, err := (&oauthSignIn{user: "mailer@example.com", token: "tok"}).Start(info); err != nil || mech != "OAUTHBEARER" {
		t.Errorf("Start with both = %q, %v", mech, err)
	}
	// XOAUTH2 only.
	a = &oauthSignIn{user: "mailer@example.com", token: "tok"}
	info = &smtp.ServerInfo{Name: "127.0.0.1", TLS: false, Auth: []string{"XOAUTH2"}}
	mech, msg, err = a.Start(info)
	if err != nil || mech != "XOAUTH2" || string(msg) != "user=mailer@example.com\x01auth=Bearer tok\x01\x01" {
		t.Errorf("Start with XOAUTH2 = %q, %q, %v", mech, msg, err)
	}
	if answer, err := a.Next([]byte("eyJlcnJvciI6ImludmFsaWRfdG9rZW4ifQ=="), true); err != nil || answer == nil || len(answer) != 0 {
		t.Errorf("Next after an XOAUTH2 challenge = %q, %v", answer, err)
	}
	if answer, err := a.Next([]byte("ok"), false); err != nil || answer != nil {
		t.Errorf("Next at the end = %q, %v", answer, err)
	}
	info = &smtp.ServerInfo{Name: "smtp.example.com", TLS: false, Auth: []string{"XOAUTH2"}}
	if _, _, err := a.Start(info); err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Errorf("XOAUTH2 without TLS = %v", err)
	}
}

func TestOAuthNotOffered(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t) // no OAuth: EHLO names no mechanism
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !strings.Contains(err.Error(), "neither OAUTHBEARER nor XOAUTH2") {
		t.Errorf("Send = %v, want an error about the mechanism", err)
	}
	if len(smtpServer.Messages()) != 0 {
		t.Error("a message was sent")
	}
}

func TestXOAUTH2SignIn(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.XOAUTH2("mailer@example.com", "token-1")
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
		t.Fatal(err)
	}
	if len(smtpServer.Messages()) != 1 || len(tokens.Requests()) != 1 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestXOAUTH2RefusedOnce(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.XOAUTH2("mailer@example.com", "token-2") // the first token is refused
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err != nil {
		t.Fatal(err)
	}
	if len(smtpServer.Messages()) != 1 || len(tokens.Requests()) != 2 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}

func TestXOAUTH2RefusedTwice(t *testing.T) {
	t.Parallel()
	smtpServer := mailtest.New(t)
	smtpServer.XOAUTH2("mailer@example.com", "token-99")
	tokens := mailtest.NewTokens(t)
	s := oauthSender(t, smtpServer.Addr, OAuth{TokenURL: tokens.URL, ClientID: "whisperwell", ClientSecret: "s3cr3t"})
	err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
	if err == nil || !errors.Is(err, ErrLater) || !strings.Contains(err.Error(), "refused the token") || !strings.Contains(err.Error(), "535") {
		t.Errorf("Send = %v, want ErrLater about a refused token", err)
	}
	if len(smtpServer.Messages()) != 0 || len(tokens.Requests()) != 2 {
		t.Errorf("%d messages, %d tokens asked for", len(smtpServer.Messages()), len(tokens.Requests()))
	}
}
