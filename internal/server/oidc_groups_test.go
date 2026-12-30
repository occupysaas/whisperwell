package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// claimed signs someone in through the provider. claims are added to the usual
// ones, which name Noam.
func (p *fakeIssuer) claimed(t *testing.T, s *site, claims string) *client {
	t.Helper()
	c := s.anonymous()
	path, _ := p.start(t, c, "claims="+claims)
	finishOIDC(t, c, path, oidcDest)
	return c
}

func (s *site) newGroup(ada *client, name string) string {
	s.t.Helper()
	return number(ada.want(201, "POST", groupPath, fmt.Sprintf(`{"name":%q}`, name)).at("groupId"))
}

// mapped is a change of the settings with these pairs of a provider's group and
// a group here.
func mapped(pairs ...string) string {
	groups := []map[string]any{}
	for i := 0; i < len(pairs); i += 2 {
		groups = append(groups, map[string]any{"providerGroup": pairs[i], "groupId": json.Number(pairs[i+1])})
	}
	body, _ := json.Marshal(map[string]any{"passwords": true, "accountDomains": []string{}, "groups": groups})
	return string(body)
}

func admins(names string) string {
	return `{"passwords":true,"accountDomains":[],"administratorGroups":[` + names + `]}`
}

// waiting returns when n connections wait for a lock.
func (s *site) waiting(n int) {
	s.t.Helper()
	for now := -1; now != n; time.Sleep(10 * time.Millisecond) {
		if err := s.db.QueryRow(s.t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&now); err != nil {
			s.t.Fatal(err)
		}
	}
}

func TestGroupMappingSettings(t *testing.T) {
	s, ada, mei, _, _ := newPeopleSite(t)
	everyone := s.everyone()
	id := s.newGroup(ada, "Support")
	settings := ada.want(200, "GET", settingsPath, "")
	equal(t, "no mappings", len(settings.at("groups").([]any)), 0)
	equal(t, "no administrators", len(settings.at("administratorGroups").([]any)), 0)

	mei.want(403, "PUT", settingsPath, mapped("Team", id))
	s.anonymous().want(401, "PUT", settingsPath, mapped("Team", id))
	long := strings.Repeat("é", 256)
	many := []string{}
	for i := range 501 {
		many = append(many, fmt.Sprint("Team ", i), id)
	}
	for _, bad := range []string{
		mapped("", id), mapped(" ", id), mapped("a\x00", id), mapped(long, id), mapped(many...),
		mapped("Team", "999"), mapped("Team", "0"), mapped("Team", everyone),
		admins(`""`), admins(`"` + long + `"`), admins(`"a\u0000"`),
	} {
		ada.want(400, "PUT", settingsPath, bad)
	}
	equal(t, "nothing saved", len(ada.want(200, "GET", settingsPath, "").at("groups").([]any)), 0)

	ada.want(204, "PUT", settingsPath, mapped("Team", id, "Team", id, "team", id))
	ada.want(204, "PUT", settingsPath, admins(`"Root","Root"`))
	settings = ada.want(200, "GET", settingsPath, "")
	// Each change left out the other part, which stays.
	equal(t, "mappings", len(settings.at("groups").([]any)), 2)
	equal(t, "administrators", fmt.Sprint(settings.at("administratorGroups")), "[Root]")
	list := ada.want(200, "GET", groupPath, "")
	equal(t, "managed", list.texts(list.body, "managed"), "false, false, true")

	// A managed group can be renamed and deleted, which removes its mappings.
	ada.want(204, "PUT", groupPath+"/"+id, `{"name":"Helpers"}`)
	ada.want(204, "DELETE", groupPath+"/"+id, "")
	equal(t, "gone", len(ada.want(200, "GET", settingsPath, "").at("groups").([]any)), 0)
}

func TestGroupsFromProvider(t *testing.T) {
	s, ada, _, noam, noamID := newPeopleSite(t)
	p := newIssuer(t, s)
	support, design := s.newGroup(ada, "Support"), s.newGroup(ada, "Design")
	members := groupPath + "/" + support + "/member"
	ada.want(204, "PUT", members+"/"+s.mei, "")
	groups := func() string { return s.groupsOf(noamID) }

	// Nothing is mapped yet.
	p.claimed(t, s, `{"groups":["Team A"]}`)
	equal(t, "unmapped", groups(), "")
	var long bool
	const life = "SELECT bool_or(expires_at > now() + interval '12 hours') FROM sessions WHERE issuer IS NOT NULL"
	if err := s.db.QueryRow(t.Context(), life).Scan(&long); err != nil {
		t.Fatal(err)
	}
	equal(t, "ordinary session", long, true)

	ada.want(204, "PUT", settingsPath, mapped("Team A", support, "Team B", support, "Team B", design))
	p.claimed(t, s, `{"groups":["Team A"]}`)
	if err := s.db.QueryRow(t.Context(), life).Scan(&long); err != nil {
		t.Fatal(err)
	}
	equal(t, "short sessions, old and new", long, false)
	noam.want(200, "GET", "/whisperwell/1/me", "") // signed in with a password

	for _, tc := range []struct{ claims, want string }{
		{`{"groups":["Team A"]}`, "Support"},
		{`{"groups":["Team B","Team A","Other"]}`, "Design, Support"},
		{`{}`, "Design, Support"},
		{`{"groups":null}`, "Design, Support"},
		{`{"groups":7}`, "Design, Support"},
		{`{"groups":["Team A",7]}`, "Design, Support"},
		{`{"groups":{"Team A":true}}`, "Design, Support"},
		{`{"groups":[` + strings.Repeat(`"x",`, 1000) + `"x"]}`, "Design, Support"},
		{`{"groups":["team a"," Team A"]}`, ""},
		{`{"groups":"Team A"}`, "Support"},
		{`{"groups":""}`, ""},
		{`{"groups":["Team A","a\u0000","` + strings.Repeat("x", 300) + `"]}`, "Support"},
		{`{"groups":[]}`, ""},
	} {
		p.claimed(t, s, tc.claims)
		equal(t, tc.claims, groups(), tc.want)
	}

	// Others keep their place until they sign in, and nobody changes it by hand.
	who := func() string {
		list := ada.want(200, "GET", members, "")
		return list.people()
	}
	equal(t, "members", who(), "Mei Tanaka")
	ada.want(400, "PUT", members+"/"+noamID, "")
	ada.want(400, "DELETE", members+"/"+s.mei, "")
	ada.want(204, "PUT", settingsPath, mapped("Team B", design))
	equal(t, "members stay", who(), "Mei Tanaka")
	ada.want(204, "PUT", members+"/"+noamID, "")
	p.claimed(t, s, `{"groups":[]}`)
	equal(t, "ordinary again", who(), "Mei Tanaka, Noam Levy")
}

func TestChangeByHandWhileMapping(t *testing.T) {
	s, ada, _, _, noamID := newPeopleSite(t)
	id := s.newGroup(ada, "Support")
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT FROM groups WHERE group_id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() {
		got, _ := ada.send("PUT", groupPath+"/"+id+"/member/"+noamID, "")
		status <- got
	}()
	s.waiting(1)
	if _, err := tx.Exec(t.Context(), "INSERT INTO provider_groups SELECT 'Team', group_id FROM groups WHERE group_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "refused", <-status, 400)
}

func TestAdministratorsFromProvider(t *testing.T) {
	s := newSite(t)
	noam := s.addUser("noam@example.com", "Noam Levy", false)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	const root, none = `{"groups":["Root"]}`, `{"groups":[]}`
	is := func(id string) (admin bool) {
		t.Helper()
		if err := s.db.QueryRow(t.Context(), "SELECT administrator FROM users WHERE user_id = $1", id).Scan(&admin); err != nil {
			t.Fatal(err)
		}
		return admin
	}
	p.claimed(t, s, root)
	equal(t, "not chosen", is(noam), false)
	ada.want(204, "PUT", settingsPath, admins(`"Root","Staff"`))
	p.claimed(t, s, root).want(200, "GET", settingsPath, "")
	p.claimed(t, s, `{}`)
	equal(t, "missing claim", is(noam), true)
	p.claimed(t, s, none).want(403, "GET", settingsPath, "")

	// Ada didn't come from the provider, but is treated the same way.
	const asAda = `{"sub":"ada","email":"ada@example.com","groups":`
	p.claimed(t, s, asAda+`[]}`)
	equal(t, "the last one stays", is(s.ada), true)
	p.claimed(t, s, root)
	p.claimed(t, s, asAda+`[]}`)
	equal(t, "set by hand", is(s.ada), false)

	// Someone who has no way to sign in doesn't count.
	if _, err := s.db.Exec(t.Context(), "UPDATE users SET administrator = true, password_hash = '' WHERE user_id = $1", s.mei); err != nil {
		t.Fatal(err)
	}
	p.claimed(t, s, none)
	equal(t, "Mei can't sign in", is(noam), true)
	if _, err := s.db.Exec(t.Context(), "INSERT INTO oidc_links (issuer, subject, user_id) VALUES ('https://former.example.org', 'mei', $1)", s.mei); err != nil {
		t.Fatal(err)
	}
	p.claimed(t, s, none)
	equal(t, "Mei has a link to another provider", is(noam), true)
	if _, err := s.db.Exec(t.Context(), "UPDATE oidc_links SET issuer = $1 WHERE user_id = $2", p.url, s.mei); err != nil {
		t.Fatal(err)
	}
	s.deactivate(s.mei)
	p.claimed(t, s, none)
	equal(t, "Mei is inactive", is(noam), true)
	if _, err := s.db.Exec(t.Context(), "UPDATE users SET active = true WHERE user_id = $1", s.mei); err != nil {
		t.Fatal(err)
	}
	p.claimed(t, s, none)
	equal(t, "Mei can sign in", is(noam), false)
}

func TestLastAdministratorsAtOnce(t *testing.T) {
	s := newSite(t)
	s.addUser("noam@example.com", "Noam Levy", true)
	p := newIssuer(t, s)
	s.signIn("ada@example.com").want(204, "PUT", settingsPath, admins(`"Root"`))
	hold, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(t.Context()) }()
	if _, err := hold.Exec(t.Context(), "SELECT FROM users FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	results := make(chan string, 2)
	for _, claims := range []string{`{"groups":[]}`, `{"sub":"ada","email":"ada@example.com","groups":[]}`} {
		c := s.anonymous()
		path, _ := p.start(t, c, "claims="+claims)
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
	s.waiting(2)
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "one", <-results, oidcDest)
	equal(t, "other", <-results, oidcDest)
	var left int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE administrator").Scan(&left); err != nil {
		t.Fatal(err)
	}
	equal(t, "administrators", left, 1)
}

func TestGroupsClaimAndScopes(t *testing.T) {
	s, ada, _, _, noamID := newPeopleSite(t)
	p := newIssuer(t, s)
	id := s.newGroup(ada, "Support")
	ada.want(204, "PUT", settingsPath, mapped("Team A", id))
	h, err := New(Config{DB: s.db, URL: s.url, OIDC: []auth.OIDCConfig{{
		Issuer: p.url, ClientID: "app", GroupsClaim: "https://example.org/teams", Scopes: " groups  email teams ",
	}}})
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
		return w.Result()
	}
	start := get(oidcPath+"/start", nil)
	u, err := start.Location()
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	equal(t, "scopes", q.Get("scope"), "openid email profile groups teams")
	code := q.Get("nonce") + "." + q.Get("code_challenge") + `.claims={"groups":[],"https://example.org/teams":["Team A"]}`
	res := get(callback+"?"+url.Values{"state": {q.Get("state")}, "code": {code}}.Encode(), start.Cookies()[0])
	equal(t, "signed in", res.Header.Get("Location"), "/")
	equal(t, "short cookie", res.Cookies()[1].MaxAge, 12*60*60)
	list := ada.want(200, "GET", groupPath+"/"+id+"/member", "")
	equal(t, "member", list.at("values", 0, "user", "userId"), noamID)
}
