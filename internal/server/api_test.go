package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

const password = "correct horse battery"

// site is a running server with an owner, Ada, and a member, Mei.
type site struct {
	t        *testing.T
	url      string
	db       *pgxpool.Pool
	ada, mei string // user IDs, as they are in paths
}

func newSite(t *testing.T) *site {
	t.Helper()
	db := storetest.New(t)
	handler, err := New(Config{App: fstest.MapFS{}, DB: db, Live: runLive(t, db)})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s := &site{t: t, url: srv.URL, db: db}
	s.ada = s.addUser("ada@example.com", "Ada Bello", auth.Owner)
	s.mei = s.addUser("mei@example.com", "Mei Tanaka", auth.Member)
	return s
}

func (s *site) addUser(email, name string, role auth.Role) string {
	s.t.Helper()
	id, err := auth.AddUser(s.t.Context(), s.db, auth.User{Email: email, DisplayName: name, Role: role}, password)
	if err != nil {
		s.t.Fatal(err)
	}
	return strconv.FormatInt(id, 10)
}

// addBare adds someone who has no way in yet.
func (s *site) addBare(email, name string, role auth.Role) string {
	s.t.Helper()
	return s.one("INSERT INTO users (email, display_name, password_hash, role) VALUES ($1, $2, '', $3) RETURNING user_id::text", email, name, role)
}

// newPeopleSite also has Noam, another member. All three are signed in.
func newPeopleSite(t *testing.T) (s *site, ada, mei, noam *client, noamID string) {
	t.Helper()
	s = newSite(t)
	noamID = s.addUser("noam@example.com", "Noam Levy", auth.Member)
	return s, s.signIn("ada@example.com"), s.signIn("mei@example.com"), s.signIn("noam@example.com"), noamID
}

func (s *site) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) one(sql string, args ...any) (out string) {
	s.t.Helper()
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *site) count(sql string) (n int) {
	s.t.Helper()
	if err := s.db.QueryRow(s.t.Context(), sql).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s *site) deactivate(id string) {
	s.t.Helper()
	s.exec("UPDATE users SET active = false WHERE user_id = $1", id)
}

// client sends requests as one person.
type client struct {
	site   *site
	http   *http.Client
	header http.Header
}

func (s *site) anonymous() *client {
	jar, _ := cookiejar.New(nil)
	return &client{site: s, http: &http.Client{Jar: jar}, header: http.Header{}}
}

func (s *site) signIn(email string) *client {
	s.t.Helper()
	c := s.anonymous()
	c.want(200, "POST", "/whisperwell/1/session", fmt.Sprintf(`{"email":%q,"password":%q}`, email, password))
	return c
}

func (s *site) withToken(email, token string) *client {
	c := s.anonymous()
	r := http.Request{Header: c.header}
	r.SetBasicAuth(email, token)
	return c
}

type reply struct {
	t    *testing.T
	body any
}

// at follows map keys and list positions into the answer.
func (r reply) at(path ...any) any {
	r.t.Helper()
	value := r.body
	for _, step := range path {
		switch step := step.(type) {
		case string:
			object, ok := value.(map[string]any)
			if !ok {
				r.t.Fatalf("no %v in %v", path, r.body)
			}
			value = object[step]
		case int:
			list, ok := value.([]any)
			if !ok || step >= len(list) {
				r.t.Fatalf("no %v in %v", path, r.body)
			}
			value = list[step]
		}
	}
	return value
}

// zulip is want for one of Zulip's operations, with a form such as role=400.
func (c *client) zulip(status int, method, path, form string) reply {
	c.site.t.Helper()
	base := "/json"
	if c.header.Get("Authorization") != "" {
		base = "/api/v1"
	}
	// A copy, because other goroutines may send at the same time.
	with := *c
	with.header = c.header.Clone()
	with.header.Set("Content-Type", "application/x-www-form-urlencoded")
	return with.want(status, method, base+path, form)
}

// send is want for other goroutines, which must not stop the test.
func (c *client) send(method, path, body string) (status int, err error) {
	req, err := http.NewRequestWithContext(c.site.t.Context(), method, c.site.url+path, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header = c.header.Clone()
	if strings.HasPrefix(path, "/json/") {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	return res.StatusCode, res.Body.Close()
}

// want sends a request and fails the test unless the answer has this status.
func (c *client) want(status int, method, path, body string) reply {
	t := c.site.t
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.site.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range c.header {
		req.Header[name] = values
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	display := data
	if strings.HasSuffix(path, "/fetch_api_key") || strings.HasSuffix(path, "/api_key/regenerate") || path == "/whisperwell/1/tokens" {
		display = []byte("(hidden)")
		if status == 201 || status == 200 {
			equal(t, "cache", res.Header.Get("Cache-Control"), "no-store")
		}
	}
	if res.StatusCode != status {
		t.Fatalf("%s %s = %d %s, want %d", method, path, res.StatusCode, display, status)
	}
	out := reply{t: t}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out.body); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, display)
		}
	}
	return out
}

// texts returns what each entry of list has for key.
func (r reply) texts(list any, key string) string {
	r.t.Helper()
	var out []string
	for _, entry := range list.([]any) {
		out = append(out, fmt.Sprint(entry.(map[string]any)[key]))
	}
	return strings.Join(out, ", ")
}

// number is an ID from an answer, as it is in paths.
func number(value any) string {
	return strconv.FormatInt(int64(value.(float64)), 10)
}

// equal also takes an ID as a string where an answer has a number.
func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if _, id := want.(string); id {
		if _, ok := got.(float64); ok {
			got = number(got)
		}
	}
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestSessions(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const session, myself = "/whisperwell/1/session", "/whisperwell/1/me"

	c := s.anonymous()
	equal(t, "signedIn", c.want(200, "GET", session, "").at("signedIn"), false)
	c.want(401, "GET", myself, "")
	c.want(401, "POST", session, `{"email":"ada@example.com","password":"wrong"}`)
	c.want(401, "POST", session, `{"email":"nobody@example.com","password":"`+password+`"}`)
	c.want(400, "POST", session, `{"email":`)
	c.want(401, "GET", myself, "")

	c.want(200, "POST", session, `{"email":" ADA@example.com ","password":"`+password+`"}`)
	now := c.want(200, "GET", session, "")
	equal(t, "administrator", now.at("administrator"), true)
	equal(t, "name", now.at("user", "displayName"), "Ada Bello")
	equal(t, "email", c.want(200, "GET", myself, "").at("emailAddress"), "ada@example.com")

	// Signing out ends the session on the server, not only in this browser.
	stolen := s.anonymous()
	req, _ := http.NewRequest("GET", s.url, nil)
	stolen.http.Jar.SetCookies(req.URL, c.http.Jar.Cookies(req.URL))
	stolen.want(200, "GET", myself, "")
	c.want(204, "DELETE", session, "")
	c.want(401, "GET", myself, "")
	stolen.want(401, "GET", myself, "")
}

func TestSessionsEnd(t *testing.T) {
	t.Parallel()
	for name, sql := range map[string]string{
		"expired":     "UPDATE sessions SET expires_at = now() - interval '1 second'",
		"deactivated": "UPDATE users SET active = false WHERE server_bot IS NULL",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			c := s.signIn("mei@example.com")
			if _, err := s.db.Exec(t.Context(), sql); err != nil {
				t.Fatal(err)
			}
			c.want(401, "GET", "/whisperwell/1/me", "")
		})
	}
}

func TestSessionCookie(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	if _, err := auth.AddUser(t.Context(), db, auth.User{Email: "ada@example.com", DisplayName: "Ada"}, password); err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{App: fstest.MapFS{}, DB: db, URL: "https://whisperwell.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	send := func(origin string) *httptest.ResponseRecorder {
		// The host differs from the public address, as behind a proxy.
		req := httptest.NewRequest("POST", "http://10.0.0.5/whisperwell/1/session", strings.NewReader(`{"email":"ada@example.com","password":"`+password+`"}`))
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	rec := send("https://whisperwell.example.com")
	// The session, and that someone signed in here before.
	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("got %d %s with %v, want two cookies", rec.Code, rec.Body, cookies)
	}
	for _, cookie := range cookies {
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie = %v, want HttpOnly, Secure and SameSite=Lax", cookie)
		}
	}
	equal(t, "status from another site", send("https://evil.example").Code, 403)
}

func TestAPITokens(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const tokens, myself = "/whisperwell/1/tokens", "/whisperwell/1/me"
	mei := s.signIn("mei@example.com")
	mei.want(400, "POST", tokens, `{"name":" "}`)
	created := mei.want(201, "POST", tokens, `{"name":"Build server","current":"`+password+`"}`)
	token := created.at("token").(string)

	script := s.withToken("mei@example.com", token)
	equal(t, "account", script.want(200, "GET", myself, "").at("userId"), s.mei)
	s.withToken("ada@example.com", token).want(401, "GET", myself, "")
	s.withToken("mei@example.com", password).want(401, "GET", myself, "")
	script.want(403, "GET", tokens, "")
	script.want(403, "POST", tokens, `{"name":"Another"}`)

	// A bad Authorization header isn't rescued by a good session.
	mei.header.Set("Authorization", "Bearer nonsense")
	mei.want(401, "GET", myself, "")
	mei.header.Del("Authorization")

	list := mei.want(200, "GET", tokens, "")
	equal(t, "name", list.at(0, "name"), "Build server")
	equal(t, "token in the list", list.at(0, "token"), nil)
	if list.at(0, "lastUsed") == nil {
		t.Error("lastUsed is empty after the token was used")
	}

	one := tokens + "/" + created.at("id").(string)
	s.signIn("ada@example.com").want(404, "DELETE", one, "")
	mei.want(204, "DELETE", one, "")
	mei.want(404, "DELETE", one, "")
	script.want(401, "GET", myself, "")
}
