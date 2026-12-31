package server

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

const (
	oidcPath = "/whisperwell/1/oidc"
	callback = oidcPath + "/callback"
	refused  = "/sign-in?error=oidc-"
)

func TestOIDCSettings(t *testing.T) {
	for _, cfg := range []Config{
		{OIDC: []auth.OIDCConfig{{Issuer: "https://example.org", ClientID: "app"}}},
		{URL: "https://example.org", OIDC: []auth.OIDCConfig{{Name: "Example"}}},
		{URL: "https://example.org", OIDC: []auth.OIDCConfig{{ClientID: "app"}}},
		{URL: "https://example.org", OIDC: []auth.OIDCConfig{{Issuer: "https://example.org"}}},
		{URL: "https://example.org", OIDC: []auth.OIDCConfig{{Issuer: "http://example.org", ClientID: "app"}}},
		{URL: "https://example.org", OIDC: []auth.OIDCConfig{{Issuer: "https://example.org?bad", ClientID: "app"}}},
	} {
		if _, err := New(cfg); err == nil {
			t.Error("accepted invalid settings")
		}
	}
	off := newSite(t).anonymous().want(200, "GET", oidcPath, "")
	equal(t, "off", len(off.at("providers").([]any)), 0)
	equal(t, "passwords", off.at("passwords"), true)
	equal(t, "forgotten", off.at("forgotten"), false)
	equal(t, "nothing else", len(off.body.(map[string]any)), 3)
}

type fakeIssuer struct {
	id          string // empty for the main provider
	url         string
	secret      string
	key         *rsa.PrivateKey
	down        atomic.Bool
	announces   atomic.Bool // that callbacks have iss
	discoveries atomic.Int32
	exchanges   atomic.Int32
	hold        chan struct{} // discovery waits until it is closed
	// Settings of the provider here, what else it says about itself, and its other addresses.
	claim, signOut string
	more           map[string]any
	extra          http.HandlerFunc
}

func newIssuer(t *testing.T, s *site) *fakeIssuer {
	p := fakeProvider(t, "")
	s.serve(p)
	return p
}

func fakeProvider(t *testing.T, id string) *fakeIssuer {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIssuer{id: id, key: key, secret: rand.Text()}
	provider := httptest.NewUnstartedServer(p)
	p.url = "http://" + provider.Listener.Addr().String()
	provider.Start()
	t.Cleanup(provider.Close)
	return p
}

// serve starts another server for the site, with these providers.
func (s *site) serve(providers ...*fakeIssuer) {
	s.t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	s.url = "http://" + srv.Listener.Addr().String()
	configs := []auth.OIDCConfig{}
	for _, p := range providers {
		configs = append(configs, auth.OIDCConfig{ID: p.id, Issuer: p.url, ClientID: "app", Name: p.id, GroupsClaim: p.claim, SignOut: p.signOut})
	}
	var err error
	if srv.Config.Handler, err = New(Config{URL: s.url, DB: s.db, OIDC: configs}); err != nil {
		s.t.Fatal(err)
	}
	srv.Start()
	s.t.Cleanup(srv.Close)
}

func (p *fakeIssuer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		p.discoveries.Add(1)
		if p.hold != nil {
			<-p.hold
		}
		if p.down.Load() {
			w.WriteHeader(503)
			return
		}
		about := map[string]any{
			"issuer": p.url, "authorization_endpoint": p.url + "/authorize",
			"token_endpoint": p.url + "/token", "jwks_uri": p.url + "/keys",
			"id_token_signing_alg_values_supported":          []string{"RS256", "HS256", "none"},
			"authorization_response_iss_parameter_supported": p.announces.Load(),
		}
		maps.Copy(about, p.more)
		_ = enc.Encode(about)
	case "/keys":
		b64 := base64.RawURLEncoding.EncodeToString
		key := map[string]string{
			"kty": "RSA", "alg": "RS256", "n": b64(p.key.N.Bytes()),
			"e": b64(big.NewInt(int64(p.key.E)).Bytes()),
		}
		_ = enc.Encode(map[string]any{"keys": []any{key}})
	case "/token":
		p.exchanges.Add(1)
		// The fake code carries the nonce, PKCE challenge and test case.
		parts := strings.SplitN(r.PostFormValue("code"), ".", 3)
		verifier := r.PostFormValue("code_verifier")
		hash := sha256.Sum256([]byte(verifier))
		id, secret, basic := r.BasicAuth()
		validClient := !basic && r.PostFormValue("client_id") == "app" || basic && id == "private" && secret == p.secret
		if !validClient || r.PostFormValue("grant_type") != "authorization_code" ||
			len(parts) != 3 || len(verifier) < 43 || base64.RawURLEncoding.EncodeToString(hash[:]) != parts[1] {
			w.WriteHeader(400)
			return
		}
		_ = enc.Encode(map[string]string{"access_token": "access-" + p.secret, "token_type": "Bearer", "id_token": p.token(parts[0], parts[2])})
	default:
		if p.extra == nil {
			http.NotFound(w, r)
			return
		}
		p.extra(w, r)
	}
}

func (p *fakeIssuer) token(nonce, scenario string) string {
	now := time.Now()
	claims := map[string]any{
		"iss": p.url, "aud": "app", "sub": "one", "nonce": nonce,
		"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		"email": "NOAM@example.com", "email_verified": true,
	}
	if more, ok := strings.CutPrefix(scenario, "claims="); ok {
		if err := json.Unmarshal([]byte(more), &claims); err != nil {
			panic(err)
		}
	}
	alg := "RS256"
	switch scenario {
	case "nonce", "aud", "iss", "azp":
		claims[scenario] = "wrong"
	case "private":
		claims["aud"] = []string{"private", "other"}
		claims["azp"] = "private"
	case "multi":
		claims["aud"] = []string{"app", "other"}
	case "expired":
		claims["exp"] = now.Add(-time.Hour).Unix()
	case "missing":
		delete(claims, "sub")
	case "none", "HS256":
		alg = scenario
	case "false":
		claims["email_verified"] = false
	case "string":
		claims["email_verified"] = "true"
	case "string-false": // GHSA-gfjf-c5f3-846x, where any text counted as yes
		claims["email_verified"] = "false"
	case "unknown":
		claims["email"] = "missing@example.com"
	case "changed":
		claims["email"] = "ada@example.com"
	case "no-email":
		delete(claims, "email")
		delete(claims, "email_verified")
	case "second":
		claims["sub"] = "two"
	case "new":
		claims["sub"], claims["email"], claims["name"] = "new", "Rosa@Example.com", " Rosa\nMartín "
	case "new-unverified":
		claims["sub"], claims["email"], claims["email_verified"] = "new", "rosa@example.com", false
	case "new-subdomain":
		claims["sub"], claims["email"] = "sub", "rosa@mail.example.com"
	case "new-nameless":
		claims["sub"], claims["email"] = "nameless", "kim@example.com"
	}
	return p.sign(claims, alg, scenario == "bad-signature")
}

func (p *fakeIssuer) sign(claims map[string]any, alg string, bad bool) string {
	encode := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	data := encode(map[string]string{"alg": alg}) + "." + encode(claims)
	sum := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	switch alg {
	case "none":
		sig = nil
	case "HS256":
		mac := hmac.New(sha256.New, p.key.N.Bytes())
		mac.Write([]byte(data))
		sig = mac.Sum(nil)
	}
	if bad {
		sig[0] ^= 1
	}
	return data + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func redirect(t *testing.T, c *client, path string) *http.Response {
	t.Helper()
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(t.Context(), "GET", c.site.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = c.header.Clone()
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	equal(t, "redirect", res.StatusCode, 302)
	equal(t, "cache", res.Header.Get("Cache-Control"), "no-store")
	return res
}

func (p *fakeIssuer) start(t *testing.T, c *client, scenario string) (string, *http.Cookie) {
	t.Helper()
	path := oidcPath + "/start?return=" + url.QueryEscape("/channels?x=1#top")
	if p.id != "" {
		path += "&provider=" + p.id
	}
	res := redirect(t, c, path)
	if len(res.Cookies()) != 1 {
		t.Fatal("missing attempt cookie")
	}
	cookie := res.Cookies()[0]
	equal(t, "cookie path", cookie.Path, callback)
	equal(t, "lifetime", cookie.MaxAge, 600)
	equal(t, "http only", cookie.HttpOnly, true)
	equal(t, "same site", cookie.SameSite, http.SameSiteLaxMode)
	return p.answer(t, c, res.Header.Get("Location"), scenario), cookie
}

func (p *fakeIssuer) callback() string {
	if p.id == "" {
		return callback
	}
	return callback + "/" + p.id
}

// answer is where the provider sends someone who came to this address.
func (p *fakeIssuer) answer(t *testing.T, c *client, address, scenario string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	equal(t, "provider", u.Scheme+"://"+u.Host+u.Path, p.url+"/authorize")
	equal(t, "callback", q.Get("redirect_uri"), c.site.url+p.callback())
	equal(t, "PKCE", q.Get("code_challenge_method"), "S256")
	equal(t, "scopes", q.Get("scope"), "openid email profile")
	equal(t, "flow", q.Get("response_type"), "code")
	if q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatal("missing flow parameters")
	}
	code := q.Get("nonce") + "." + q.Get("code_challenge") + "." + scenario
	return p.callback() + "?" + url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {p.url}}.Encode()
}

func finishOIDC(t *testing.T, c *client, path, want string) {
	t.Helper()
	res := redirect(t, c, path)
	equal(t, "destination", res.Header.Get("Location"), want)
	if len(res.Cookies()) == 0 || res.Cookies()[0].Path != callback || res.Cookies()[0].MaxAge >= 0 {
		t.Error("attempt cookie not cleared")
	}
	if strings.HasPrefix(want, refused) {
		c.want(401, "GET", "/whisperwell/1/me", "")
	}
}

func TestOIDC(t *testing.T) {
	s, _, _, _, id := newPeopleSite(t)
	p := newIssuer(t, s)
	p.down.Store(true)
	info := s.anonymous().want(200, "GET", oidcPath, "")
	equal(t, "ID", info.at("providers", 0, "id"), "main")
	equal(t, "name", info.at("providers", 0, "name"), "single sign-on")
	equal(t, "lazy", p.discoveries.Load(), int32(0))
	equal(t, "down", redirect(t, s.anonymous(), oidcPath+"/start").Header.Get("Location"), refused+"unavailable")
	s.signIn("mei@example.com")
	p.down.Store(false)
	for _, bad := range []string{"//example.org", "/\\example.org", "https://example.org", "/\n/evil", "/%2fexample.org", "/a%5Cb", "relative"} {
		equal(t, "unsafe return", redirect(t, s.anonymous(), oidcPath+"/start?return="+url.QueryEscape(bad)).Header.Get("Location"), refused+"refused")
	}
	for _, scenario := range []string{"state", "duplicate", "response-issuer", "error", "nonce", "aud", "multi", "iss", "azp", "missing", "expired", "none", "HS256", "bad-signature", "false", "string", "string-false", "unknown"} {
		t.Run(scenario, func(t *testing.T) {
			c := s.anonymous()
			path, cookie := p.start(t, c, scenario)
			want := "refused"
			switch scenario {
			case "state":
				path = strings.Replace(path, "state=", "state=x", 1)
			case "duplicate":
				path += "&state=again"
			case "response-issuer":
				path = strings.Replace(path, "iss=", "iss=x", 1)
			case "error":
				path += "&error=denied&error_description=private"
			case "false", "string", "string-false":
				want = "unverified"
			case "unknown":
				want = "no-account"
			}
			finishOIDC(t, c, path, refused+want)
			if scenario == "state" {
				equal(t, "exchange before state", p.exchanges.Load(), int32(0))
				c.header.Set("Cookie", cookie.Name+"="+cookie.Value)
				finishOIDC(t, c, strings.Replace(path, "state=x", "state=", 1), refused+"expired")
			}
		})
	}
	expired := s.anonymous()
	path, _ := p.start(t, expired, "normal")
	if _, err := s.db.Exec(t.Context(), "UPDATE oidc_attempts SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	finishOIDC(t, expired, path, refused+"expired")

	setActive := func(active bool) {
		if _, err := s.db.Exec(t.Context(), "UPDATE users SET active = $1 WHERE user_id = $2", active, id); err != nil {
			t.Fatal(err)
		}
	}
	setActive(false)
	c := s.anonymous()
	path, _ = p.start(t, c, "second")
	finishOIDC(t, c, path, refused+"inactive")
	setActive(true)
	const dest = "/channels?x=1#top"
	for _, scenario := range []string{"normal", "second", "changed", "no-email", "inactive"} {
		c := s.anonymous()
		path, cookie := p.start(t, c, scenario)
		switch scenario {
		case "second":
			finishOIDC(t, c, path, refused+"no-account")
			continue
		case "no-email":
			if _, err := s.db.Exec(t.Context(), "UPDATE users SET email = $1 WHERE user_id = $2", "new@example.com", id); err != nil {
				t.Fatal(err)
			}
		case "inactive":
			setActive(false)
			finishOIDC(t, c, path, refused+"inactive")
			continue
		}
		finishOIDC(t, c, path, dest)
		equal(t, "identity", c.want(200, "GET", "/whisperwell/1/me", "").at("userId"), id)
		c.want(403, "GET", "/whisperwell/1/people", "")
		c.want(204, "DELETE", "/whisperwell/1/session", "")
		c.header.Set("Cookie", cookie.Name+"="+cookie.Value)
		finishOIDC(t, c, path, refused+"expired")
	}
	equal(t, "discovery cached", p.discoveries.Load(), int32(2))
}

func TestOIDCConcurrentLinks(t *testing.T) {
	const dest = "/channels?x=1#top"
	for _, tc := range []struct{ other, want string }{
		{"second", refused + "no-account"},
		{"normal", dest}, // the same person in two tabs
	} {
		t.Run(tc.other, func(t *testing.T) {
			s := newSite(t)
			id := s.addUser("noam@example.com", "Noam Levy", auth.Member)
			p := newIssuer(t, s)
			// Holding the account makes both attempts look for a link before either saves one.
			hold, err := s.db.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = hold.Rollback(t.Context()) }()
			if _, err := hold.Exec(t.Context(), "SELECT FROM users WHERE user_id = $1 FOR UPDATE", id); err != nil {
				t.Fatal(err)
			}
			results := make(chan string, 2)
			for _, scenario := range []string{"normal", tc.other} {
				c := s.anonymous()
				path, _ := p.start(t, c, scenario)
				go func() {
					res, err := c.http.Get(s.url + path)
					if err != nil {
						results <- err.Error()
						return
					}
					_ = res.Body.Close()
					results <- res.Header.Get("Location")
				}()
			}
			for waiting := 0; waiting < 2; time.Sleep(10 * time.Millisecond) {
				if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting); err != nil {
					t.Fatal(err)
				}
			}
			if err := hold.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := []string{<-results, <-results}
			slices.Sort(got)
			equal(t, "results", strings.Join(got, " "), dest+" "+tc.want)
		})
	}
}

func TestOIDCConfidentialClient(t *testing.T) {
	s := newSite(t)
	s.addUser("noam@example.com", "Noam Levy", auth.Member)
	p := newIssuer(t, s)
	const origin = "https://example.org"
	h, err := New(Config{DB: s.db, URL: origin, OIDC: []auth.OIDCConfig{{Issuer: p.url, ClientID: "private", ClientSecret: p.secret, Name: "Example"}}})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string, cookie *http.Cookie) *http.Response {
		req := httptest.NewRequest("GET", path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), p.secret) || strings.Contains(w.Header().Get("Location"), p.secret) {
			t.Fatal("client secret exposed")
		}
		return w.Result()
	}
	start := get(oidcPath+"/start", nil)
	u, err := start.Location()
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	equal(t, "fixed callback", q.Get("redirect_uri"), origin+callback)
	attempt := start.Cookies()[0]
	equal(t, "secure attempt", attempt.Secure, true)
	code := q.Get("nonce") + "." + q.Get("code_challenge") + ".private"
	res := get(callback+"?"+url.Values{"state": {q.Get("state")}, "code": {code}}.Encode(), attempt)
	equal(t, "default return", res.Header.Get("Location"), "/")
	if len(res.Cookies()) != 2 || !res.Cookies()[1].Secure || res.Cookies()[1].Name != "whisperwell_session" {
		t.Error("missing secure session")
	}
}
