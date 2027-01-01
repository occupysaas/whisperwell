package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/bots"
	"github.com/occupysaas/whisperwell/internal/channels"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/exports"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func readJSON(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

// key gives c's person an API key.
func (c *client) key(email string) *client {
	c.site.t.Helper()
	made := c.want(201, "POST", "/whisperwell/1/tokens", `{"name":"zulip","current":"`+password+`"}`)
	return c.site.withToken(email, made.at("token").(string))
}

// Every operation of Zulip refuses the wrong address and the wrong way to sign
// in, and is either built or says that it isn't supported.
func TestZulipAccess(t *testing.T) {
	t.Parallel()
	var all []struct {
		ID, Method, Path, Who string
		Browser, LeftOut      bool
	}
	readJSON(t, "../zulipapi/operations.json", &all)
	list, err := os.ReadFile("../../api/built.txt")
	if err != nil {
		t.Fatal(err)
	}
	built := []string{}
	for line := range strings.Lines(string(list)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			built = append(built, line)
		}
	}
	slices.Sort(built)
	a := zulipapi.New(&auth.Service{})
	registerZulip(a, &bots.Service{}, &people.Service{}, &channels.Service{}, &messages.Service{}, &files.Service{}, &exports.Service{}, &events.Service{}, "")
	if !slices.Equal(built, a.Built()) {
		t.Errorf("api/built.txt has %v, the server %v", built, a.Built())
	}

	s, _, mei, _, _ := newPeopleSite(t)
	stranger, key := s.anonymous(), mei.key("mei@example.com")
	values := strings.NewReplacer("{email}", "noam@example.com", "{emoji_name}", "tada", "{domain}", "example.com",
		"{fragment}", "x/y", "{filename}", "4e/x.png", "{user_id_or_email}", "noam@example.com")
	refused := func(c *client, status int, code, method, path string) {
		t.Helper()
		if got := c.want(status, method, path, "").at("code"); got != code {
			t.Errorf("%s %s has code %v, want %s", method, path, got, code)
		}
	}
	for _, o := range all {
		path := values.Replace(o.Path)
		for strings.Contains(path, "{") {
			path = path[:strings.Index(path, "{")] + "1" + path[strings.Index(path, "}")+1:]
		}
		isBuilt := slices.Contains(built, o.ID)
		here, browser := "/api/v1"+path, "/json"+path
		switch {
		case o.LeftOut:
			refused(stranger, 404, "NOT_SUPPORTED", o.Method, here)
			refused(mei, 404, "NOT_SUPPORTED", o.Method, browser)
			continue
		case o.Who == "anyone":
			if !isBuilt {
				refused(stranger, 404, "NOT_SUPPORTED", o.Method, here)
			}
			if !o.Browser {
				refused(mei, 404, "BAD_REQUEST", o.Method, browser)
				continue
			}
		default:
			refused(stranger, 401, "UNAUTHORIZED", o.Method, here)
			refused(mei, 401, "UNAUTHORIZED", o.Method, here) // a session
			if !isBuilt {
				refused(key, 404, "NOT_SUPPORTED", o.Method, here)
			}
		}
		if o.Who == "key" {
			refused(mei, 404, "NOT_SUPPORTED", o.Method, browser)
			continue
		}
		refused(stranger, 401, "UNAUTHORIZED", o.Method, browser)
		refused(key, 401, "UNAUTHORIZED", o.Method, browser)
		if !isBuilt {
			refused(mei, 404, "NOT_SUPPORTED", o.Method, browser)
		}
	}
}

func TestZulipAddresses(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	c := s.anonymous()
	for _, path := range []string{"/api/", "/api/v1/", "/api/v2/messages", "/api/v1/nothing", "/json/nothing", "/json/", "/api/v1/messages/x"} {
		equal(t, path, c.want(404, "GET", path, "").at("code"), "BAD_REQUEST")
	}
	wrong := c.want(405, "PUT", "/api/v1/messages", "")
	equal(t, "message", wrong.at("msg"), "Method Not Allowed")
	equal(t, "methods", len(wrong.at("allowed_methods").([]any)), 3)
	c.want(204, "OPTIONS", "/api/v1/messages", "")
	c.want(405, "DELETE", "/api/v1/server_settings", "")

	c.header.Set("Authorization", "Bearer something")
	c.want(400, "GET", "/api/v1/messages", "")
	c.header.Set("Authorization", "Basic !")
	c.want(401, "GET", "/api/v1/messages", "")
	c = s.withToken("ada@example.com", "whisperwell_WRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWXYZ")
	equal(t, "wrong key", c.want(401, "GET", "/api/v1/messages", "").at("msg"), "Invalid API key")
}

func TestZulipOtherSites(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	key := ada.key("ada@example.com")
	for _, c := range []*client{ada, key} {
		c.header.Set("Origin", "https://elsewhere.example")
		c.header.Set("Sec-Fetch-Site", "cross-site")
	}
	equal(t, "code", ada.want(403, "POST", "/json/messages", "").at("code"), "CSRF_FAILED")
	equal(t, "code of GET", ada.want(403, "GET", "/json/messages", "").at("code"), "CSRF_FAILED")
	// The key is in the request itself, so no page can use it without knowing it.
	equal(t, "code", key.want(404, "POST", "/api/v1/saved_snippets", "").at("code"), "NOT_SUPPORTED")
}

func TestZulipKeyLimit(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	c := s.withToken("ada@example.com", "whisperwell_WRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWXYZ")
	for range 1000 {
		status, err := func() (int, error) {
			req, err := http.NewRequestWithContext(t.Context(), "GET", s.url+"/api/v1/messages", nil)
			if err != nil {
				return 0, err
			}
			req.Header = c.header
			res, err := c.http.Do(req)
			if err != nil {
				return 0, err
			}
			return res.StatusCode, res.Body.Close()
		}()
		if err != nil {
			t.Fatal(err)
		}
		if status == 429 {
			limited := c.want(429, "GET", "/api/v1/messages", "")
			equal(t, "code", limited.at("code"), "RATE_LIMIT_HIT")
			if wait, _ := limited.at("retry-after").(float64); wait <= 0 {
				t.Errorf("retry-after = %v", limited.at("retry-after"))
			}
			return
		}
	}
	t.Error("wrong keys are never limited")
}

// The mock server answers with the same file.
func TestServerSettings(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, URL: "https://chat.example.com", Version: "0.1.0",
		OIDC: []auth.OIDCConfig{{ID: "main", Name: "Example ID", Issuer: "https://id.example.com", ClientID: "x", ClientSecret: "y"}}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/v1/server_settings", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var got, want any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("%d %v %s", w.Code, err, w.Body)
	}
	readJSON(t, "../../web/mock/server_settings.json", &want)
	a, _ := json.MarshalIndent(got, "", "  ")
	b, _ := json.MarshalIndent(want, "", "  ")
	if string(a) != string(b) {
		t.Errorf("got %s, want %s", a, b)
	}

	r.Header.Set("User-Agent", "ZulipInvalid/1.0")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"is_incompatible":true`) {
		t.Errorf("a program that is too old isn't told so: %s", w.Body)
	}
	s.exec("UPDATE sign_in_settings SET passwords = false")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"email_auth_enabled":false`) {
		t.Errorf("passwords are off: %s", w.Body)
	}
}
