package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// newProxiedSite is a site that believes X-Forwarded-For, so that a test can
// come from any address.
func newProxiedSite(t *testing.T) *site {
	s := newSite(t)
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db,
		Proxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *site) from(address string) *client {
	c := s.anonymous()
	c.header.Set("X-Forwarded-For", address)
	return c
}

func details(email, password string) string {
	return fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
}

// fill makes every count so far reach its limit.
func (s *site) fill() {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), "UPDATE sign_in_attempts SET failures = 100"); err != nil {
		s.t.Fatal(err)
	}
}

func TestSignInLimits(t *testing.T) {
	t.Parallel()
	s := newProxiedSite(t)
	stranger := s.from("203.0.113.1")
	for i := range 10 {
		// The same address in other letters is the same account.
		stranger.want(401, "POST", sessionPath, details([]string{"mei@example.com", "MEI@example.com"}[i%2], "wrong"))
		stranger.want(401, "POST", sessionPath, details("nobody@example.com", "wrong"))
	}
	// Now even the right password doesn't help, and an unknown address looks the same.
	stranger.want(429, "POST", sessionPath, details("nobody@example.com", password))
	req, err := http.NewRequestWithContext(t.Context(), "POST", s.url+sessionPath, strings.NewReader(details("mei@example.com", password)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-For", "203.0.113.1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	equal(t, "status", res.StatusCode, 429)
	if wait, err := strconv.Atoi(res.Header.Get("Retry-After")); err != nil || wait < 1 || wait > 15*60 {
		t.Errorf("Retry-After = %q", res.Header.Get("Retry-After"))
	}
	stranger.want(429, "POST", sessionPath, details("mei@example.com", password))

	// Others aren't held up: Mei elsewhere, and someone else at the same address.
	s.from("203.0.113.2").want(200, "POST", sessionPath, details("mei@example.com", password))
	ada := s.from("203.0.113.1")
	ada.want(200, "POST", sessionPath, details("ada@example.com", password))

	// The log has one entry for each, and not what was typed for an unknown account.
	ada.want(200, "GET", peoplePath, "")
	equal(t, "entries", s.count("SELECT count(*) FROM audit_entries WHERE category = 'signIn'"), 2)
	equal(t, "account", s.one("SELECT concat_ws(' ', action, object_id, object_name, changes->0->>'changedTo') FROM audit_entries WHERE object_type = 'users' AND category = 'signIn'"),
		"limited "+s.mei+" Mei Tanaka 203.0.113.1")
	equal(t, "unknown account", s.one("SELECT object_id || object_name FROM audit_entries WHERE object_type = 'network'"), "")

	// It ends by itself.
	if _, err := s.db.Exec(t.Context(), "UPDATE sign_in_attempts SET since = since - interval '15 minutes'"); err != nil {
		t.Fatal(err)
	}
	stranger.want(200, "POST", sessionPath, details("mei@example.com", password))
}

func TestRightPasswordsDontCount(t *testing.T) {
	t.Parallel()
	s := newProxiedSite(t)
	for range 12 {
		s.from("203.0.113.1").want(200, "POST", sessionPath, details("mei@example.com", password))
	}
	// Someone who gets it right after all starts over.
	c := s.from("203.0.113.1")
	for range 2 {
		for range 9 {
			c.want(401, "POST", sessionPath, details("ada@example.com", "wrong"))
		}
		s.from("203.0.113.1").want(200, "POST", sessionPath, details("ada@example.com", password))
	}
}

func TestStrangersDontLockOut(t *testing.T) {
	t.Parallel()
	s := newProxiedSite(t)
	mei := s.from("203.0.113.5")
	mei.want(200, "POST", sessionPath, details("mei@example.com", password))
	mei.want(204, "DELETE", sessionPath, "")

	s.from("203.0.113.1").want(401, "POST", sessionPath, details("mei@example.com", "wrong"))
	s.fill()
	s.from("203.0.113.2").want(429, "POST", sessionPath, details("mei@example.com", password))
	// Mei was here before, and gets in from anywhere with this browser.
	mei.header.Set("X-Forwarded-For", "203.0.113.6")
	mei.want(200, "POST", sessionPath, details("mei@example.com", password))
	mei.want(204, "DELETE", sessionPath, "")
	for range 10 {
		mei.want(401, "POST", sessionPath, details("mei@example.com", "wrong"))
	}
	mei.want(429, "POST", sessionPath, details("mei@example.com", password))

	// Someone else's browser is not a known one for Mei, but a link makes it one.
	ada := s.from("203.0.113.7")
	ada.want(200, "POST", sessionPath, details("ada@example.com", password))
	token := ada.want(200, "POST", "/whisperwell/1/people/"+s.mei+"/link", "").at("token")
	other := s.from("203.0.113.8")
	other.want(429, "POST", sessionPath, details("mei@example.com", password))
	other.want(204, "POST", "/whisperwell/1/password", fmt.Sprintf(`{"token":%q,"password":"a new long password"}`, token))
	other.want(200, "POST", sessionPath, details("mei@example.com", "a new long password"))
}

func TestCurrentPasswordLimit(t *testing.T) {
	t.Parallel()
	s := newProxiedSite(t)
	mei := s.from("203.0.113.1")
	mei.want(200, "POST", sessionPath, details("mei@example.com", password))
	change := func(current string) string {
		return fmt.Sprintf(`{"current":%q,"password":"a new long password"}`, current)
	}
	for range 10 {
		mei.want(400, "PUT", "/whisperwell/1/password", change("wrong"))
	}
	mei.want(429, "PUT", "/whisperwell/1/password", change(password))
	mei.want(200, "GET", "/whisperwell/1/me", "")
}

func TestSecretLimits(t *testing.T) {
	t.Parallel()
	s := newProxiedSite(t)
	mei := s.from("203.0.113.1")
	mei.want(200, "POST", sessionPath, details("mei@example.com", password))
	token := mei.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Script"}`).at("token").(string)
	with := func(token string) *client {
		c := s.withToken("mei@example.com", token)
		c.header.Set("X-Forwarded-For", "203.0.113.1")
		return c
	}
	const myself = "/whisperwell/1/me"
	with("wrong").want(401, "GET", myself, "")
	s.fill()
	with("wrong").want(429, "GET", myself, "")
	with(token).want(200, "GET", myself, "")

	anyone := s.from("203.0.113.1")
	anyone.want(429, "POST", "/whisperwell/1/password", `{"token":"wrong","password":"a new long password"}`)
	form := s.from("203.0.113.1")
	form.header.Set("Content-Type", "application/x-www-form-urlencoded")
	form.want(429, "POST", "/oauth/token", url.Values{"client_id": {"wrong"}, "client_secret": {"wrong"}}.Encode())
	// An expired access token still gets the answer that makes a program renew it.
	program := s.from("203.0.113.1")
	program.header.Set("Authorization", "Bearer oat_expired")
	program.want(401, "GET", myself, "")
	// The session doesn't suffer.
	mei.want(200, "GET", myself, "")
}
