package server

import (
	"encoding/hex"
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"
)

const logoutPath = oidcPath + "/logout"

func note(p *fakeIssuer, id string) map[string]any {
	return map[string]any{"iss": p.url, "aud": "app", "iat": time.Now().Add(time.Minute).Unix(), "jti": id, "sub": "one",
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}}}
}

func (s *site) logout(path, raw string, want int) {
	s.t.Helper()
	c := s.anonymous()
	c.header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, err := c.send("POST", path, url.Values{"logout_token": {raw}}.Encode())
	if err != nil {
		s.t.Fatal(err)
	}
	equal(s.t, "logout", status, want)
}

func TestLogoutNotes(t *testing.T) {
	s, _, _, _, _ := newPeopleSite(t)
	p, other := fakeProvider(t, ""), fakeProvider(t, "work")
	s.serve(p, other)
	c := p.signIn(t, s, `{"sid":"first"}`, oidcDest)
	lands(t, c, other.link(t, c, ""), "/account")
	second := other.signIn(t, s, `{"sid":"first"}`, oidcDest)
	n := note(p, "a")
	for _, alg := range []string{"none", "HS256", "RS256"} {
		s.logout(logoutPath, p.sign(n, alg, alg == "RS256"), 400)
	}
	for _, key := range []string{"iss", "aud", "iat", "jti", "events", "sub"} {
		bad := maps.Clone(n)
		delete(bad, key)
		s.logout(logoutPath, p.sign(bad, "RS256", false), 400)
	}
	for k, v := range map[string]any{
		"aud": "else", "iss": other.url, "nonce": nil, "azp": "else",
		"iat": time.Now().Add(-time.Hour).Unix(), "jti": "", "events": map[string]any{"other": map[string]any{}},
		"sid": 7, "sub": "", "exp": 1, "nbf": time.Now().Add(time.Hour).Unix(),
	} {
		bad := maps.Clone(n)
		bad[k] = v
		s.logout(logoutPath, p.sign(bad, "RS256", false), 400)
	}
	future := maps.Clone(n)
	future["iat"] = time.Now().Add(time.Hour).Unix()
	s.logout(logoutPath, p.sign(future, "RS256", false), 400)
	s.logout(logoutPath, other.sign(n, "RS256", false), 400)
	raw := p.sign(n, "RS256", false)
	s.logout(logoutPath+"/work", raw, 400)
	s.logout(logoutPath+"/main", raw, 400)
	s.logout(logoutPath+"/work", other.sign(note(other, "a"), "RS256", false), 200)
	second.want(401, "GET", "/whisperwell/1/me", "")
	late := note(p, "late")
	late["iat"] = time.Now().Add(-time.Minute).Unix()
	s.logout(logoutPath, p.sign(late, "RS256", false), 200)
	wrong := note(p, "b")
	wrong["sid"], wrong["sub"] = "first", "someone"
	s.logout(logoutPath, p.sign(wrong, "RS256", false), 200)
	c.want(200, "GET", "/whisperwell/1/me", "")
	s.logout(logoutPath, raw, 200)
	c.want(401, "GET", "/whisperwell/1/me", "")
}

func TestLogoutLimit(t *testing.T) {
	s := newSite(t)
	newIssuer(t, s)
	for range 100 {
		s.logout(logoutPath, "bad", 400)
	}
	s.logout(logoutPath, "bad", 429)
}

func TestProviderLogout(t *testing.T) {
	s, _, _, passwordBrowser, _ := newPeopleSite(t)
	live := *s
	p := newIssuer(t, s)
	browser := p.signIn(t, s, `{"sid":"stay"}`, oidcDest)
	browser.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Demo"}`)
	phone := s.anonymous()
	start := redirect(t, phone, oidcPath+"/start/main?mobile_flow_otp="+strings.Repeat("0", 64))
	end := redirect(t, phone, p.answer(t, phone, start.Header.Get("Location"), `claims={"sid":"leave"}`))
	if !strings.HasPrefix(end.Header.Get("Location"), "zulip://") {
		t.Fatal("phone refused")
	}
	address, err := url.Parse(end.Header.Get("Location"))
	if err != nil {
		t.Fatal("phone address")
	}
	key, err := hex.DecodeString(address.Query().Get("otp_encrypted_api_key"))
	if err != nil {
		t.Fatal("phone key")
	}
	const email = "noam@example.com"
	app := live.withToken(email, string(key))
	fresh := app.zulip(200, "POST", "/users/me/api_key/regenerate", "").at("api_key").(string)
	app = live.withToken(email, fresh)
	q := app.zulip(200, "POST", "/register", "event_types=%5B%5D")
	events := "/api/v1/events?queue_id=" + url.QueryEscape(q.at("queue_id").(string)) + "&last_event_id=" + number(q.at("last_event_id"))

	pending := s.anonymous()
	path, _ := p.start(t, pending, `claims={"sid":"leave"}`)
	n := note(p, "phone")
	delete(n, "sub")
	n["sid"] = "leave"
	raw := p.sign(n, "RS256", false)

	// Hold the queue until the request has authenticated on the other server.
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err = tx.Exec(t.Context(), "LOCK TABLE event_queues IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		status, err := app.send("GET", events, "")
		if err != nil {
			t.Error(err)
		}
		done <- status
	}()
	s.waiting(1)
	s.logout(logoutPath, raw, 200)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "live request", <-done, 401)
	equal(t, "only script", s.count("SELECT count(*) FROM api_tokens"), 1)
	finishOIDC(t, pending, path, refused+"expired")
	path, _ = p.start(t, pending, `claims={"sid":"leave"}`)
	finishOIDC(t, pending, path, "/channels?x=1#top")
	s.logout(logoutPath, raw, 200)
	pending.want(200, "GET", "/whisperwell/1/me", "")
	browser.want(200, "GET", "/whisperwell/1/me", "")
	s.logout(logoutPath, p.sign(note(p, "all"), "RS256", false), 200)
	pending.want(401, "GET", "/whisperwell/1/me", "")
	browser.want(401, "GET", "/whisperwell/1/me", "")
	passwordBrowser.want(200, "GET", "/whisperwell/1/me", "")
	equal(t, "script remains", s.count("SELECT count(*) FROM api_tokens"), 1)
}
