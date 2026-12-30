package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// answers gives p a userinfo endpoint and returns how often it was asked.
func (p *fakeIssuer) answers(t *testing.T, reply func(w http.ResponseWriter)) *atomic.Int32 {
	asked := &atomic.Int32{}
	p.more = map[string]any{"userinfo_endpoint": p.url + "/userinfo"}
	p.extra = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/userinfo" {
			t.Errorf("asked for %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer access-"+p.secret {
			t.Error("asked without the access token")
		}
		reply(w)
	}
	return asked
}

func TestGroupsFromUserinfo(t *testing.T) {
	s, ada, _, _, noamID := newPeopleSite(t)
	p := fakeProvider(t, "")
	p.claim = "realm_access.roles"
	var status int
	var body, location string
	asked := p.answers(t, func(w http.ResponseWriter) {
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	s.serve(p)
	support, design := s.newGroup(ada, "Support"), s.newGroup(ada, "Design")
	groups := func() string { return s.groupsOf(noamID) }
	provider := func() map[string]any {
		return ada.want(200, "GET", settingsPath, "").at("providers", 0).(map[string]any)
	}
	equal(t, "claim", provider()["groupsClaim"], "realm_access.roles")
	equal(t, "signing out", provider()["signOut"], false)

	status, body = 200, `{"sub":"one","realm_access":{"roles":["Team A"]}}`
	p.claimed(t, s, `{}`)
	equal(t, "nothing is mapped", asked.Load(), int32(0))
	ada.want(204, "PUT", settingsPath, mapped("Team A", support, "Team B", design))

	p.claimed(t, s, `{"realm_access":{"roles":["Team B"]}}`)
	equal(t, "from the ID token", groups(), "Design")
	p.claimed(t, s, `{"realm_access":{"roles":7}}`)
	equal(t, "not usable", groups(), "Design")
	equal(t, "problem", provider()["groupsProblem"], "unusable")
	equal(t, "the ID token has it", asked.Load(), int32(0))
	p.claimed(t, s, `{}`)
	equal(t, "from userinfo", groups(), "Support")
	equal(t, "asked", asked.Load(), int32(1))

	const other = `{"sub":"two","realm_access":{"roles":["Team B"]}}`
	for _, tc := range []struct {
		name, body, problem string
		status              int
		location            string
	}{
		{"another person", other, "person", 200, ""},
		{"nobody", `{"realm_access":{"roles":["Team B"]}}`, "person", 200, ""},
		{"no groups", `{"sub":"one"}`, "missing", 200, ""},
		{"a list", `[]`, "userinfo", 200, ""},
		{"nothing", ``, "userinfo", 200, ""},
		{"signed", `a.b.c`, "userinfo", 200, ""},
		{"too much", `{"sub":"one","x":"` + strings.Repeat("x", 1<<20) + `","realm_access":{"roles":[]}}`, "userinfo", 200, ""},
		{"an error", `{"sub":"one","realm_access":{"roles":[]}}`, "userinfo", 500, ""},
		{"not allowed", `{"sub":"one","realm_access":{"roles":[]}}`, "userinfo", 401, ""},
		{"a redirect", ``, "userinfo", 302, "/elsewhere"},
		{"not usable", `{"sub":"one","realm_access":{"roles":[1]}}`, "unusable", 200, ""},
	} {
		s.exec("DELETE FROM group_problems")
		status, body, location = tc.status, tc.body, tc.location
		p.claimed(t, s, `{}`)
		equal(t, tc.name, groups(), "Support")
		equal(t, tc.name+": problem", provider()["groupsProblem"], any(tc.problem))
		if provider()["groupsProblemAt"] == nil {
			t.Error("the problem has no time")
		}
	}
	location = ""

	// Someone else's success doesn't hide it, but time does.
	status, body = 200, `{"sub":"one","realm_access":{"roles":[]}}`
	p.claimed(t, s, `{}`)
	equal(t, "an empty list", groups(), "")
	equal(t, "still there", provider()["groupsProblem"], "unusable")
	s.exec("UPDATE group_problems SET at = now() - interval '8 days'")
	equal(t, "a week later", provider()["groupsProblem"], nil)

	body = `{"sub":"one","realm_access":{"roles":["Root"]}}`
	ada.want(204, "PUT", settingsPath, admins(`"Root"`))
	p.claimed(t, s, `{}`).want(200, "GET", settingsPath, "")

	// Nobody asks when groups come another way.
	before := asked.Load()
	s.exec("UPDATE sign_in_settings SET groups_provider = 'partners'")
	p.claimed(t, s, `{}`)
	equal(t, "not asked", asked.Load(), before)
}

func TestUserinfoAtABadAddress(t *testing.T) {
	s := newSite(t)
	s.addUser("noam@example.com", "Noam Levy", auth.Member)
	for _, address := range []any{"http://login.example.org/userinfo", "https://user@login.example.org/userinfo", ""} {
		p := fakeProvider(t, "")
		p.more = map[string]any{"userinfo_endpoint": address}
		s.serve(p)
		s.exec("DELETE FROM oidc_links")
		s.exec("DELETE FROM group_problems")
		ada := s.signIn("ada@example.com")
		ada.want(204, "PUT", settingsPath, admins(`"Root"`))
		p.claimed(t, s, `{}`)
		equal(t, fmt.Sprint(address), ada.want(200, "GET", settingsPath, "").at("providers", 0, "groupsProblem"), "missing")
	}
}
