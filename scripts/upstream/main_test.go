package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	answers = "| Version | 13.5, released 2026-12-11 |\nSee GHSA-5555-5555-5555.\n\n### Answers\n\n| Notice or release | Date | Answer | Details |\n|---|---|---|---|\n" +
		"| 13.6 | 2027-01-02 | No security fix | |\n| v13.7 | | No security fix | |\n" +
		"| [GHSA-2222-2222-2222](x) | | Doesn't apply | like GHSA-5555-5555-5555, which was withdrawn |\n| GHSA-6666-6666-6666 | | Withdrawn | |\n"
	before = "GHSA-5555-5555-5555\n- [GHSA-3333-3333-3333](x): a withdrawn right\n- [GHSA-4444-4444-4444](x): files, withdrawn\n"

	oldOnes  = `{"ghsa_id":"GHSA-2222-2222-2222","severity":"low"},{"ghsa_id":"GHSA-3333-3333-3333","severity":"low"}`
	newOne   = `{"ghsa_id":"GHSA-5555-5555-5555","severity":"high","summary":"@someone <b>","vulnerabilities":[{"patched_versions":"13.7; 12.9"},{"patched_versions":"[x](http://evil.example) 13.7"}]}`
	pin      = `{"tag_name":"13.5","published_at":"2026-12-11T10:00:00Z"},{"tag_name":"12.7","published_at":"2026-12-11T09:00:00Z"}`
	answered = `{"tag_name":"13.6","published_at":"2027-01-02T10:00:00Z"}`
)

// github answers with these lists, and keeps the issues that are opened.
type github struct {
	advisories, releases, issues string
	author                       string
	opened                       []map[string]any
}

func (g *github) start(t *testing.T) *watcher {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/repos/us/ours/issues":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			g.opened = append(g.opened, body)
			fmt.Fprintf(w, `{"user":{"login":%q},"labels":[{"name":"upstream-security"}]}`, g.author)
		case strings.HasSuffix(r.URL.Path, "/security-advisories"):
			// Two pages, when there is a |.
			first, second, more := strings.Cut(g.advisories, "|")
			if r.URL.Query().Get("page") == "2" {
				first = second
			} else if more {
				w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next", <x>; rel="last"`, srv.URL, r.URL.Path))
			}
			fmt.Fprint(w, first)
		case strings.HasSuffix(r.URL.Path, "/zulip/releases"):
			fmt.Fprint(w, g.releases)
		case r.URL.Path == "/repos/us/ours/issues":
			fmt.Fprint(w, g.issues)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &watcher{api: srv.URL, repository: "us/ours", client: srv.Client()}
}

func TestLook(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		github
		want, problem string
	}{
		"nothing new":             {github: github{advisories: "[" + oldOnes + "]"}},
		"a new notice":            {github: github{advisories: "[" + newOne + "," + oldOnes + "]"}, want: "GHSA-5555-5555-5555"},
		"on the second page":      {github: github{advisories: "[" + oldOnes + "]|[" + newOne + "]"}, want: "GHSA-5555-5555-5555"},
		"withdrawn":               {github: github{advisories: `[{"ghsa_id":"GHSA-5555-5555-5555","withdrawn_at":"2027-01-01T00:00:00Z"},` + oldOnes + "]"}},
		"opened already":          {github: github{advisories: "[" + newOne + "," + oldOnes + "]", issues: `[{"title":"Zulip: GHSA-5555-5555-5555","user":{"login":"github-actions[bot]"}}]`}},
		"opened by a stranger":    {github: github{advisories: "[" + newOne + "," + oldOnes + "]", issues: `[{"title":"Zulip: GHSA-5555-5555-5555","user":{"login":"mallory"}}]`}, want: "GHSA-5555-5555-5555"},
		"a pull request":          {github: github{advisories: "[" + newOne + "," + oldOnes + "]", issues: `[{"title":"Zulip: GHSA-5555-5555-5555","user":{"login":"github-actions[bot]"},"pull_request":{}}]`}, want: "GHSA-5555-5555-5555"},
		"twice in the list":       {github: github{advisories: "[" + newOne + "," + oldOnes + "]|[" + newOne + "]"}, want: "GHSA-5555-5555-5555"},
		"an opened one is gone":   {github: github{advisories: "[" + oldOnes + "]", issues: `[{"title":"Zulip: GHSA-5555-5555-5555","user":{"login":"github-actions[bot]"}}]`}, problem: "no GHSA-5555-5555-5555 any more"},
		"a preview":               {github: github{advisories: "[" + oldOnes + "]", releases: `[{"tag_name":"14.0-rc.1","published_at":"2027-01-09T10:00:00Z"},` + answered + "," + pin + "]"}, want: "14.0-rc.1"},
		"a new release":           {github: github{advisories: "[" + oldOnes + "]", releases: `[{"tag_name":"13.7","published_at":"2027-01-09T10:00:00Z"},` + answered + "," + pin + "]"}, want: "13.7"},
		"an older line":           {github: github{advisories: "[" + oldOnes + "]", releases: `[` + answered + `,{"tag_name":"12.8","published_at":"2027-01-01T10:00:00Z"},` + pin + "]"}, want: "12.8"},
		"an empty answer":         {github: github{advisories: "[]"}, problem: "no GHSA-2222-2222-2222 any more"},
		"no list":                 {github: github{advisories: "null"}, problem: "no list"},
		"one is gone":             {github: github{advisories: `[{"ghsa_id":"GHSA-2222-2222-2222"}]`}, problem: "no GHSA-3333-3333-3333 any more"},
		"an answered one is gone": {github: github{advisories: `[{"ghsa_id":"GHSA-3333-3333-3333"}]`}, problem: "no GHSA-2222-2222-2222 any more"},
		"our version is gone":     {github: github{advisories: "[" + oldOnes + "]", releases: "[]"}, problem: "no 13.5"},
		"an odd identifier":       {github: github{advisories: `[{"ghsa_id":"GHSA-7777-7777-7777 @all"},` + newOne + "," + oldOnes + "]"}, want: "GHSA-5555-5555-5555", problem: "odd identifier"},
		"an odd release's name":   {github: github{advisories: "[" + oldOnes + "]", releases: `[{"tag_name":"13.7 @all","published_at":"2027-01-09T10:00:00Z"},` + pin + "]"}, problem: "odd name"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := tt.github
			if g.releases == "" {
				g.releases = "[" + answered + "," + pin + "]"
			}
			if g.issues == "" {
				g.issues = "[]"
			}
			fresh, err := g.start(t).look(t.Context(), answers, before)
			if tt.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tt.problem) {
					t.Errorf("error = %v, want %q", err, tt.problem)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, i := range fresh {
				got = append(got, strings.TrimPrefix(i.Title, "Zulip: "))
			}
			if s := strings.Join(got, " "); s != tt.want {
				t.Errorf("new = %q, want %q", s, tt.want)
			}
		})
	}
}

// The issue has only what can't be anything else than an identifier or a version.
func TestIssue(t *testing.T) {
	t.Parallel()
	g := &github{author: robot}
	w := g.start(t)
	var a advisory
	if err := json.Unmarshal([]byte(newOne), &a); err != nil {
		t.Fatal(err)
	}
	if err := w.open(t.Context(), a.issue()); err != nil {
		t.Fatal(err)
	}
	body := g.opened[0]["body"].(string)
	for _, want := range []string{"Severity: high", "Fixed in: 13.7, 12.9\n", "within: 2 days", "/advisories/GHSA-5555-5555-5555"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	for _, bad := range []string{"@someone", "<b>", "evil"} {
		if strings.Contains(body, bad) {
			t.Errorf("%q is in %s", bad, body)
		}
	}
	g.author = "someone"
	if err := w.open(t.Context(), a.issue()); err == nil {
		t.Error("an issue that the next run wouldn't recognize is no error")
	}
}

func first(a, _ map[string]bool) map[string]bool { return a }

// The real files name a version and all of the notices from before it.
func TestFiles(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile("../../docs/upstream.md")
	if err != nil {
		t.Fatal(err)
	}
	if pinned.FindSubmatch(page) == nil {
		t.Error("docs/upstream.md names no version")
	}
	list, err := os.ReadFile("../../docs/upstream-before.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, id := range slices.Collect(maps.Keys(first(entries("", string(list))))) {
		seen[id] = advisoryID.MatchString(id)
		if !seen[id] {
			t.Errorf("%q is no identifier", id)
		}
	}
	if len(seen) != 55 {
		t.Errorf("docs/upstream-before.md has %d notices, want 55", len(seen))
	}
}
