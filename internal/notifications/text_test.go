package notifications

import (
	"strings"
	"testing"
)

func TestPlain(t *testing.T) {
	for page, want := range map[string]string{
		`<p>Hi <span class="user-mention">@Ada</span>, see <a href="/x">this</a>.</p>` + "\n" + `<p>Bye &lt;b&gt;</p>`: "Hi @Ada, see this.\nBye <b>",
		"<ul>\n<li>one</li>\n<li>two</li>\n</ul>":                                                                                         "- one\n- two",
		"<div class=\"codehilite\"><pre><code>a\n  b\n</code></pre></div>":                                                                "a\n  b",
		`<div class="spoiler-block"><div class="spoiler-header"><p>End</p></div><div class="spoiler-content"><p>They win</p></div></div>`: "End\n…",
		"<p>Is <math xmlns=\"http://www.w3.org/1998/Math/MathML\"><semantics><mrow><mi>lunch</mi><mo>&lt;</mo></mrow><annotation encoding=\"application/x-tex\">lunch &lt;</annotation></semantics></math> so?</p>": "Is lunch < so?",
		"<p>a<br>\nb <em>c</em> d</p>": "a\nb c d",
	} {
		if got := plain(page); got != want {
			t.Errorf("%s\n is %q\nnot %q", page, got, want)
		}
	}
	if got := []rune(plain("<p>" + strings.Repeat("ü", 5000) + "</p>")); len(got) != mostText {
		t.Errorf("%d letters", len(got))
	}
}
