package server

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

const (
	forgottenPath = "/whisperwell/1/password/forgotten"
	resetPath     = "/whisperwell/1/password"
	another       = "another long password"
)

func setNew(token, password string) string {
	return `{"token":"` + token + `","password":"` + password + `"}`
}

var linkToken = regexp.MustCompile(`/password#([A-Z2-7]+)`)

// text returns what message n says, without the line breaks that email adds.
func text(t *testing.T, smtp *mailtest.Server, n int) string {
	t.Helper()
	messages := smtp.Messages()
	if len(messages) <= n {
		t.Fatalf("%d messages, want more than %d", len(messages), n)
	}
	return strings.ReplaceAll(messages[n].Data, "=\r\n", "")
}

// tokenIn returns the secret of the link in message n.
func tokenIn(t *testing.T, smtp *mailtest.Server, n int) string {
	t.Helper()
	found := linkToken.FindStringSubmatch(text(t, smtp, n))
	if found == nil {
		t.Fatalf("no link in %s", text(t, smtp, n))
	}
	return found[1]
}

// newForgottenSite can send emails. ask sends one now, instead of after an answer.
func newForgottenSite(t *testing.T) (s *site, ada, mei *client, smtp *mailtest.Server, ask func(email string)) {
	s, ada, mei, _, _ = newPeopleSite(t)
	smtp, sender := withMail(s)
	accounts := &auth.Service{DB: s.db, Mail: sender}
	return s, ada, mei, smtp, func(email string) {
		t.Helper()
		if err := accounts.SendForgotten(t.Context(), email, "fr", mailSite); err != nil {
			t.Fatal(err)
		}
	}
}

// later lets the pause between two emails pass.
func (s *site) later() {
	s.exec("UPDATE password_requests SET created_at = created_at - interval '6 minutes'")
}

func TestForgottenPassword(t *testing.T) {
	t.Parallel()
	s, _, mei, smtp, ask := newForgottenSite(t)
	stranger := s.anonymous()
	equal(t, "offered", stranger.want(200, "GET", "/whisperwell/1/oidc", "").at("forgotten"), true)

	// Everyone gets the same answer.
	for _, email := range []string{"nobody@example.com", " MEI@example.com "} {
		stranger.want(204, "POST", forgottenPath, `{"email":"`+email+`","language":"de"}`)
	}
	for _, body := range []string{`{}`, `{"email":""}`, `{"email":"mei"}`, `{"email":"Mei <mei@example.com>"}`} {
		stranger.want(400, "POST", forgottenPath, body)
	}
	for end := time.Now().Add(time.Minute); len(smtp.Messages()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no email")
		}
	}
	equal(t, "to", smtp.Messages()[0].To, "mei@example.com")
	if got := text(t, smtp, 0); !strings.Contains(got, `lang=3D"de"`) {
		t.Errorf("not in the language of the page: %s", got)
	}
	ask("nobody@example.com")
	ask("mei@example.com") // too soon
	equal(t, "one email", len(smtp.Messages()), 1)

	// The link works once and ends the sessions. The browser becomes a known one.
	mei.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Demo","current":"`+password+`"}`)
	mei.zulip(200, "POST", "/fetch_api_key", "username=mei@example.com&password="+url.QueryEscape(password))
	token := tokenIn(t, smtp, 0)
	stranger.want(400, "POST", resetPath, setNew(token, "short"))
	stranger.want(204, "POST", resetPath, setNew(token, another))
	equal(t, "all keys ended", s.count("SELECT count(*) FROM api_tokens"), 0)
	stranger.want(400, "POST", resetPath, setNew(token, another))
	mei.want(401, "GET", "/whisperwell/1/me", "")
	stranger.want(401, "POST", sessionPath, details("mei@example.com", password))
	stranger.want(200, "POST", sessionPath, details("mei@example.com", another))
	equal(t, "nothing kept", s.count("SELECT count(*) FROM password_requests"), 0)
}

func TestForgottenLinks(t *testing.T) {
	t.Parallel()
	s, ada, mei, smtp, ask := newForgottenSite(t)
	stranger := s.anonymous()
	mei.want(204, "PUT", "/whisperwell/1/language", `"he"`)

	// A stranger who asks ends neither an administrator's link nor an earlier one.
	invitation := ada.want(200, "POST", "/whisperwell/1/people/"+s.mei+"/link", "").at("token").(string)
	ask("mei@example.com")
	s.later()
	ask("mei@example.com")
	equal(t, "two emails", len(smtp.Messages()), 2)
	if got := text(t, smtp, 0); !strings.Contains(got, `lang=3D"he"`) {
		t.Errorf("not in the chosen language: %s", got)
	}
	first, second := tokenIn(t, smtp, 0), tokenIn(t, smtp, 1)
	stranger.want(204, "POST", resetPath, setNew(first, another))
	// The new password ends all of them.
	stranger.want(400, "POST", resetPath, setNew(second, another))
	stranger.want(400, "POST", resetPath, setNew(invitation, another))

	// After an hour a link no longer works.
	s.exec("DELETE FROM password_requests")
	ask("mei@example.com")
	s.exec("UPDATE password_requests SET created_at = created_at - interval '61 minutes'")
	stranger.want(400, "POST", resetPath, setNew(tokenIn(t, smtp, 2), another))

	// Only one of two people with the same link can use it.
	ask("mei@example.com")
	token := tokenIn(t, smtp, 3)
	var both sync.WaitGroup
	answers := make([]int, 2)
	for i := range answers {
		c := s.anonymous()
		both.Go(func() { answers[i], _ = c.send("POST", resetPath, setNew(token, another)) })
	}
	both.Wait()
	if answers[0]+answers[1] != 204+400 {
		t.Errorf("two at once = %v, want 204 and 400", answers)
	}

	// Nor does one for an account that was deactivated, even if it comes back.
	ask("mei@example.com")
	token = tokenIn(t, smtp, 4)
	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	stranger.want(400, "POST", resetPath, setNew(token, another))
	ask("mei@example.com")
	equal(t, "nothing for a deactivated account", len(smtp.Messages()), 5)
	ada.zulip(200, "POST", "/users/"+s.mei+"/reactivate", "")
	stranger.want(400, "POST", resetPath, setNew(token, another))
}

func TestForgottenWithoutPassword(t *testing.T) {
	t.Parallel()
	s, _, _, smtp, ask := newForgottenSite(t)
	// Someone who was invited gets a link, but not someone who only uses a provider.
	s.exec("UPDATE users SET password_hash = '' WHERE user_id = $1", s.mei)
	ask("mei@example.com")
	s.anonymous().want(204, "POST", resetPath, setNew(tokenIn(t, smtp, 0), another))

	s.exec("INSERT INTO oidc_links (issuer, subject, user_id) VALUES ('https://login.example.org', 'mei', $1)", s.mei)
	ask("mei@example.com")
	tokenIn(t, smtp, 1) // it has a password too
	s.later()
	s.exec("UPDATE users SET password_hash = '' WHERE user_id = $1", s.mei)
	ask("mei@example.com")
	got := text(t, smtp, 2)
	if linkToken.MatchString(got) || !strings.Contains(got, mailSite+"/sign-in") {
		t.Errorf("want a way to the sign-in page and no link to set a password: %s", got)
	}
	ask("mei@example.com")
	equal(t, "too soon", len(smtp.Messages()), 3)
}

func TestForgottenNotOffered(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	stranger := s.anonymous()
	equal(t, "without a mail server", stranger.want(200, "GET", "/whisperwell/1/oidc", "").at("forgotten"), false)
	stranger.want(409, "POST", forgottenPath, `{"email":"ada@example.com"}`)

	smtp, sender := withMail(s)
	accounts := &auth.Service{DB: s.db, Mail: sender}
	stranger = s.anonymous()
	s.exec("UPDATE sign_in_settings SET passwords = false")
	equal(t, "without passwords", stranger.want(200, "GET", "/whisperwell/1/oidc", "").at("forgotten"), false)
	stranger.want(403, "POST", forgottenPath, `{"email":"ada@example.com"}`)
	if err := accounts.SendForgotten(t.Context(), "ada@example.com", "", mailSite); err != nil {
		t.Error(err)
	}
	equal(t, "no email", len(smtp.Messages()), 0)

	// When the mail server refuses, nobody has to wait for the next try.
	s.exec("UPDATE sign_in_settings SET passwords = true")
	smtp.Answer("RCPT", "550 no such mailbox")
	if err := accounts.SendForgotten(t.Context(), "ada@example.com", "", mailSite); err == nil {
		t.Error("a refused message gave no error")
	}
	smtp.Answer("RCPT", "ok")
	if err := accounts.SendForgotten(t.Context(), "ada@example.com", "", mailSite); err != nil {
		t.Error(err)
	}
	equal(t, "sent", len(smtp.Messages()), 1)
}

func TestForgottenLimits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	withMail(s)
	stranger := s.anonymous()
	for i := range 5 {
		// Known and unknown addresses count alike, in any case.
		stranger.want(204, "POST", forgottenPath, `{"email":"`+[]string{"ada", "ADA"}[i%2]+`@example.com"}`)
		stranger.want(204, "POST", forgottenPath, `{"email":"nobody@example.com"}`)
	}
	stranger.want(429, "POST", forgottenPath, `{"email":"ada@example.com"}`)
	stranger.want(429, "POST", forgottenPath, `{"email":"nobody@example.com"}`)
	for i := range 8 { // the two refusals count for the network
		stranger.want(204, "POST", forgottenPath, `{"email":"person`+string(rune('a'+i))+`@example.com"}`)
	}
	stranger.want(429, "POST", forgottenPath, `{"email":"last@example.com"}`)
	// From then on new addresses add nothing to the database.
	counts := s.count("SELECT count(*) FROM sign_in_attempts")
	stranger.want(429, "POST", forgottenPath, `{"email":"more@example.com"}`)
	equal(t, "counts", s.count("SELECT count(*) FROM sign_in_attempts"), counts)
	// Signing in has its own count.
	stranger.want(200, "POST", sessionPath, details("ada@example.com", password))
}
