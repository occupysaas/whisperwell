package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const signedOut = oidcPath + "/signed-out"

// leaving is a provider that people sign out at too.
func leaving(t *testing.T, id string) *fakeIssuer {
	p := fakeProvider(t, id)
	p.signOut = "true"
	p.more = map[string]any{"end_session_endpoint": p.url + "/logout?theme=dark"}
	return p
}

func TestSignOutAtProvider(t *testing.T) {
	s := newSite(t)
	p := leaving(t, "")
	s.serve(p)
	c := p.signIn(t, s, asMei, oidcDest)
	equal(t, "setting", s.signIn("ada@example.com").want(200, "GET", settingsPath, "").at("providers", 0, "signOut"), true)

	// Neither a GET nor another site can do it.
	c.want(200, "GET", sessionPath, "")
	lands(t, c, signedOut, "/sign-in")
	c.header.Set("Sec-Fetch-Site", "cross-site")
	c.want(403, "DELETE", sessionPath, "")
	c.header.Del("Sec-Fetch-Site")
	c.want(200, "GET", "/whisperwell/1/me", "")

	reply := c.want(200, "DELETE", sessionPath, "")
	c.want(401, "GET", "/whisperwell/1/me", "")
	u, err := url.Parse(reply.at("url").(string))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	state := q.Get("state")
	equal(t, "endpoint", u.Scheme+"://"+u.Host+u.Path, p.url+"/logout")
	if state == "" {
		t.Fatal("missing state")
	}
	q.Del("state")
	equal(t, "nothing else", q.Encode(), url.Values{
		"client_id": {"app"}, "post_logout_redirect_uri": {s.url + signedOut}, "theme": {"dark"},
	}.Encode())
	equal(t, "nothing at the provider", p.discoveries.Load(), int32(1))

	// Each way back uses up the cookie, so put it in by hand.
	for _, tc := range []struct{ query, want string }{
		{"?state=" + state, "/sign-in?signed-out"},
		{"?state=x" + state, "/sign-in"},
		{"?state=" + state + "&state=" + state, "/sign-in"},
		{"?state=", "/sign-in"},
		{"", "/sign-in"},
		{"?state=" + state + "&return=https://example.org&post_logout_redirect_uri=https://example.org", "/sign-in?signed-out"},
	} {
		back := s.signIn("mei@example.com")
		back.header.Set("Cookie", "whisperwell_signed_out="+state)
		lands(t, back, signedOut+tc.query, tc.want)
		back.want(200, "GET", "/whisperwell/1/me", "") // a session that began meanwhile stays
	}
	lands(t, s.anonymous(), signedOut+"?state="+state, "/sign-in")

	// The browser's own cookie works once.
	c = p.signIn(t, s, asMei, oidcDest)
	u, _ = url.Parse(c.want(200, "DELETE", sessionPath, "").at("url").(string))
	path := signedOut + "?state=" + u.Query().Get("state")
	res := redirect(t, c, path)
	equal(t, "back", res.Header.Get("Location"), "/sign-in?signed-out")
	equal(t, "cookie", res.Cookies()[0].HttpOnly && res.Cookies()[0].SameSite == http.SameSiteLaxMode && res.Cookies()[0].Path == signedOut, true)
	lands(t, c, path, "/sign-in")
	c.want(204, "DELETE", sessionPath, "")
}

func TestSignOutHereOnly(t *testing.T) {
	s := newSite(t)
	main, partners := leaving(t, ""), fakeProvider(t, "partners")
	partners.more = map[string]any{"end_session_endpoint": partners.url + "/logout"}
	s.serve(main, partners)
	s.signIn("mei@example.com").want(204, "DELETE", sessionPath, "") // a password
	s.exec("INSERT INTO oidc_links (issuer, subject, user_id) VALUES ($1, 'mei', $2)", partners.url, s.mei)
	partners.signIn(t, s, asMei, oidcDest).want(204, "DELETE", sessionPath, "") // turned off
	s.anonymous().want(204, "DELETE", sessionPath, "")
}

func TestSignOutWithoutTheProvider(t *testing.T) {
	s := newSite(t)
	for name, change := range map[string]func(*testing.T, *fakeIssuer){
		"no endpoint": func(_ *testing.T, p *fakeIssuer) { p.more = nil },
		"plain HTTP":  func(_ *testing.T, p *fakeIssuer) { p.more["end_session_endpoint"] = "http://login.example.org/logout" },
		"not a text":  func(_ *testing.T, p *fakeIssuer) { p.more["end_session_endpoint"] = 7 },
		"down":        func(_ *testing.T, p *fakeIssuer) { p.down.Store(true) },
		"no answer": func(t *testing.T, p *fakeIssuer) {
			p.hold = make(chan struct{})
			t.Cleanup(func() { close(p.hold) }) // before the provider's server stops, which waits for it
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := leaving(t, "")
			change(t, p)
			s.serve(p)
			// The session began before this server started, so it knows nothing yet.
			c := s.anonymous()
			c.header.Set("Cookie", "whisperwell_session="+strings.ReplaceAll(name, " ", "-"))
			s.exec(`INSERT INTO sessions (token_hash, user_id, expires_at, issuer)
				VALUES (sha256(convert_to($1, 'UTF8')), $2, now() + interval '1 hour', $3)`, strings.ReplaceAll(name, " ", "-"), s.mei, p.url)
			c.want(200, "GET", "/whisperwell/1/me", "")
			c.want(204, "DELETE", sessionPath, "")
			c.want(401, "GET", "/whisperwell/1/me", "")
		})
	}
}
