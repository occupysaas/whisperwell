package search

import (
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for input, want := range map[string]string{
		"CAFÉ cafe\u0301 Ｆｏｏ１２":                 "cafe cafe foo12",
		"中文本 ｶﾅ ไทย":                            "中文 文本 本 カナ ナ ไท ทย ย",
		"語":                                     "語",
		"दिन दान":                               "दिन दान",
		"한국어 회의를":                               Fold("한국어") + " " + Fold("회의를"),
		"l’école d'accord":                      "l ecole d accord",
		"می\u200cخواهم":                         "میخواهم",
		"مَرْحَبًا שָׁלוֹם":                     "مرحبا שלום",
		"don't O’Neil a2-b3_4":                  "don t o neil a2 b3 4",
		"https://example.org/x?a=1 me@test.net": "https example org x a 1 me test net",
		"bad\xfftext\x00!!!":                    "bad text",
		strings.Repeat("Z", 5000):               strings.Repeat("z", 5000),
	} {
		if got := strings.Join(Words(input), " "); got != want {
			t.Errorf("%q got %q want %q", input, got, want)
		}
	}
}

func TestFormula(t *testing.T) {
	page := "<p>Is " + "<math xmlns=\"http://www.w3.org/1998/Math/MathML\"><semantics><mrow><mi>lunch</mi><mo>&lt;</mo></mrow><annotation encoding=\"application/x-tex\">lunch &lt;</annotation></semantics></math>" + " lunch?</p>"
	if d := Read(page); strings.TrimSpace(d.Text) != "Is lunch < lunch?" {
		t.Errorf("%q", d.Text)
	}
	if got, want := Mark(page, func(w string) bool { return w == "lunch" }), strings.Replace(page, " lunch?", ` <span class="highlight">lunch</span>?`, 1); got != want {
		t.Error(got)
	}
}

func TestMark(t *testing.T) {
	page := `<a href="deploy.png">de<code>ploy</code></a> &amp; <span class="user-mention">@Ada</span>`
	want := `<a href="deploy.png"><span class="highlight">de</span><code><span class="highlight">ploy</span></code></a> &amp; <span class="user-mention">@<span class="highlight">Ada</span></span>`
	if got := Mark(page, func(w string) bool { return w == "deploy" || w == "ada" }); got != want {
		t.Fatal(got)
	}
	if d := Read(page); !d.Image || !d.Link || d.Text != "deploy & @Ada" {
		t.Fatal(d)
	}
}
