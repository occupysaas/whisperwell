package webhooks

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func equal(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestSlackText(t *testing.T) {
	for text, want := range map[string]string{
		"*bold* and _italic_ and ~struck~":              "**bold** and *italic* and ~~struck~~",
		"(*bold*), *one*\n*two*":                        "(**bold**), **one**\n**two**",
		"2*3*4 snake_case_name a~b~c":                   "2*3*4 snake_case_name a~b~c",
		"`*code*` ** *":                                 "`*code*` ** *",
		"*_both_*":                                      "***both***",
		"<https://example.com|Example> <http://a.test>": "[Example](https://example.com) http://a.test",
		"<https://example.com?a=1&b=2|x>":               "[x](https://example.com?a=1&b=2)",
		"<http://localhost:3000/x>":                     "http://localhost:3000/x",
		"<mailto:kim@example.com|Kim>":                  "mailto:kim@example.com",
		"<!channel> <@U1> a < b > c":                    "<!channel> <@U1> a < b > c",
	} {
		equal(t, text, slackMarks(slackLinks(text)), want)
	}
	// Nothing takes much longer because a text has thousands of marks.
	start := time.Now()
	for _, piece := range []string{" *", "*a", " *a", "<", "<a.", "<http://a|"} {
		text := strings.Repeat(piece, 200_000)
		slackMarks(slackLinks(text))
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("long texts took %v", took)
	}
}

func TestSlackMessage(t *testing.T) {
	for body, want := range map[string][2]string{
		`{"channel":"#alerts","text":"Hi","icon_emoji":":tada:"}`:                                {"alerts", ":tada: Hi"},
		`{"text":"Fallback","blocks":[{"type":"rich_text","elements":[]}]}`:                      {"", "Fallback"},
		`{"blocks":[{"type":"unheard_of"},{"type":"divider"}]}`:                                  {"", "----"},
		`{"attachments":[{"title":"A","title_link":"javascript:x","ts":"1700000000.5"}]}`:        {"", "## A\n\n<time:2023-11-14T22:13:20+00:00>"},
		`{"attachments":[{"fields":[{"title":"Load","value":3},{"title":"Up","value":false}]}]}`: {"", "**Load**: 3\n**Up**: false"},
		`{}`: {"", ""},
	} {
		p, err := parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		topic, text, err := slack(p)
		if err != nil {
			t.Errorf("%s: %v", body, err)
		}
		equal(t, "topic of "+body, topic, want[0])
		equal(t, "text of "+body, text, want[1])
	}
	for _, body := range []string{`[]`, `"x"`, `null`, `{"text":5}`, `{"blocks":{"a":1}}`, `{"blocks":[1]}`, `{"attachments":[{"ts":"soon"}]}`} {
		p, err := parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := slack(p); err != errShape {
			t.Errorf("%s: %v", body, err)
		}
	}
	for _, body := range []string{``, `{`, `{} {}`, `text`} {
		if _, err := parse([]byte(body)); err == nil {
			t.Errorf("%q is JSON", body)
		}
	}
}

// Anyone can write in a public repository, so nothing there may notify people here or
// leave its quote.
func TestGitHubFromStrangers(t *testing.T) {
	p, err := parse([]byte(`{"ref":"refs/heads/@**all**","compare":"https://example.com/c","deleted":false,"forced":false,
		"commits":[{"id":"0123456789abcdef","url":"https://example.com/1","message":"@**all** @*everyone*\nmore","author":{"name":"@**all**"}}],
		"sender":{"login":"kim"},"repository":{"name":"tools"}}`))
	if err != nil {
		t.Fatal(err)
	}
	nobody := func(string) (string, error) { return "", nil }
	event, topic, text, err := gitHub("push", p, gitHubOptions{}, nobody)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "event", event, "push_commits")
	equal(t, "topic", topic, "tools / @**all**")
	equal(t, "text", text, "kim [pushed](https://example.com/c) 1 commit to branch @_**all**. Commits by @_**all** (1).\n\n* @_**all** @_*everyone* ([0123456789a](https://example.com/1))")
	equal(t, "quote", quoted("```\n@**all**\n`````"), "`````` quote\n```\n@**all**\n`````\n``````")

	for _, kind := range []string{"push", "issues", "pull_request", "release", "star", "ping", "team", "discussion", "gollum", "check_run", "edited"} {
		for _, body := range []string{`{}`, `[]`, `null`, `{"action":5}`, `{"action":"edited","changes":[],"sender":{}}`, `{"action":"opened","sender":{"login":"kim"},"repository":{"name":null}}`} {
			p, err := parse([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, text, err := gitHub(kind, p, gitHubOptions{}, nobody); err == nil && text != "" {
				t.Errorf("%s %s: %q", kind, body, text)
			}
		}
	}
}

func TestWants(t *testing.T) {
	for query, want := range map[string]bool{
		"": true, `only_events=["push*"]`: true, `only_events=["issues"]`: false, `only_events=[]`: false, `exclude_events=["push_?ommits"]`: false,
		`exclude_events=["push_[!c]*"]`: true, `only_events=["push*"]&exclude_events=["*"]`: false, `exclude_events=[]`: true,
	} {
		values, _ := url.ParseQuery(query)
		if got, err := wants(values, "push_commits"); err != nil || got != want {
			t.Errorf("%s = %v, %v", query, got, err)
		}
	}
	if _, err := wants(url.Values{"only_events": {"push"}}, "push_commits"); err == nil {
		t.Error("a list that isn't one works")
	}
}
