package mrkdwn

import (
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/markup"
)

func TestText(t *testing.T) {
	c := Names{Person: func(id string) (int64, string, bool) { return 1, "Ada Bello", id == "U1" }, Channel: func(id string) (int64, string, bool) { return 7, "general", id == "C1" }}
	for slack, want := range map[string]string{
		"*bold* _italic_ ~gone~": "**bold** *italic* ~~gone~~",
		"snake_case_name 2*3*4":  "snake_case_name 2*3*4",
		"*a* *b*":                "**a** **b**",
		"(*a*), _*b*_":           "(**a**), ***b***",
		"* not bold*":            "** not bold**",
		"`*code* &lt;a&gt; <http://a.example|a>`":     "`*code* <a> a`",
		"see ```if a &lt; b {\n  *x*\n}``` now":       "see \n```\nif a < b {\n  *x*\n}\n```\n now",
		"<@U1> in <#C1|general> and <#C9|other>":      "@**Ada Bello|1** in #**general** and #other",
		"<@U9|bo> <@U8>":                              "@bo @U8",
		"<!subteam^S1|@writers> <!date^1^{date}|May>": "@writers May",
		"<!subteam^S1>":                               "@S1",
		"<mailto:ada@example.com|ada@example.com>":    "ada@example.com",
		"<https://example.com/a_b_c> _x_":             "https://example.com/a_b_c *x*",
		"<https://example.com/(a)|a [b]>":             "[a (b)](https://example.com/%28a%29)",
		"&gt; quoted\nnot":                            "> quoted\n\nnot",
		"a\n&gt;&gt;&gt; b\nc":                        "a\n> b\n> c",
		"• one\n• two":                                "* one\n* two",
		"a \x000\x00 `b`":                             "a 0 `b`",
		"1 &lt; 2 &amp;&amp; 3":                       "1 < 2 && 3",
	} {
		if got, _, _ := c.Markdown(slack); got != want {
			t.Errorf("%q:\n%q, want\n%q", slack, got, want)
		}
	}
}

func TestEmoji(t *testing.T) {
	for name := range codes {
		if _, _, ok := Emoji(name); !ok {
			t.Errorf("%s isn't here", name)
		}
	}
	for name, want := range map[string]string{"thumbsup": "1f44d", "+1::skin-tone-3": "1f44d", "dog": "1f436", "dog2": "1f415", "point_up": "261d", "x": "274c", "flag-sg": "1f1f8-1f1ec", "tada": "1f389", "face_with_party_horn_and_party_hat": "1f973",
		"flag-zz": "", "flag-..": "", "our-logo": "", "": ""} {
		ours, code, ok := Emoji(name)
		if !ok {
			code = ""
		}
		if code != want || ok && markup.EmojiCode(ours) != want {
			t.Errorf("%s: %s, %s", name, ours, code)
		}
	}
	for code, ours := range names {
		if _, back, _ := Emoji(EmojiName(ours, code)); back != code {
			t.Errorf("%s is called %s, which is another", ours, EmojiName(ours, code))
		}
	}
	if got := EmojiName("working_on_it", "1f6e0"); got == "" {
		t.Error("no name")
	}
	for ours, want := range map[string]string{"+1": "+1", "puppy": "dog", "tada": "tada", "shrug": "shrug", "dog": "dog2"} {
		if got := EmojiName(ours, markup.EmojiCode(ours)); got != want {
			t.Errorf("%s is called %s, want %s", ours, got, want)
		}
	}
}

func TestPieces(t *testing.T) {
	code := "before\n```\n" + strings.Repeat("x y z\n", 3000) + "```"
	all := Pieces(code)
	for _, p := range all {
		if n := len([]rune(p)); n > markup.MaxContent || strings.Count(p, "```")%2 != 0 {
			t.Errorf("%d characters, %d fences", n, strings.Count(p, "```"))
		}
	}
	if got := strings.Count(strings.Join(all, ""), "x y z"); len(all) != 2 || got != 3000 {
		t.Errorf("%d pieces with %d lines", len(all), got)
	}
	if all := Pieces(strings.Repeat("é", 25000)); len(all) != 3 || len([]rune(strings.Join(all, ""))) != 25000 {
		t.Errorf("%d pieces", len(all))
	}
	// The code ends where the first message does.
	if all := Pieces("```\n" + strings.Repeat("a", 9976) + "\n```\n" + strings.Repeat("b", 50)); len(all) != 2 || strings.Contains(all[1], "`") {
		t.Errorf("%d pieces, the last is %q", len(all), all[len(all)-1])
	}
}
