package markup

import (
	_ "embed"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// zulipSays has about 2,000 texts, some written by hand and most put together at random,
// with the HTML that a real Zulip gave for each.
//
//go:embed testdata/zulip.json
var zulipSays []byte

func TestLikeZulip(t *testing.T) {
	var said struct {
		Ada, Channel int
		Cases        [][2]string
	}
	if err := json.Unmarshal(zulipSays, &said); err != nil {
		t.Fatal(err)
	}
	ada := User{ID: said.Ada, Name: "Ada Bello"}
	o := Options{
		ByName:   map[string]User{"Ada Bello": ada, "ada bello": ada},
		ByID:     map[int]User{ada.ID: ada},
		Channels: map[string]ChannelInfo{"Garden": {ID: said.Channel}},
	}
	var different []map[string]string
	for _, c := range said.Cases {
		got, err := Render(t.Context(), c[0], o)
		if err != nil {
			t.Errorf("%q: %v", c[0], err)
		} else if alike(got.HTML) != alike(c[1]) && !strings.Contains(c[1], "katex") {
			different = append(different, map[string]string{"text": c[0], "zulip": c[1], "ours": got.HTML})
		}
	}
	if len(different) > 0 {
		t.Errorf("%d of %d differ", len(different), len(said.Cases))
		if path := os.Getenv("WHISPERWELL_DIFFERENCES"); path != "" {
			data, _ := json.MarshalIndent(different, "", " ")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

var highlighted = regexp.MustCompile(`(?s)<pre><span></span><code>.*?</code></pre>`)
var spans = regexp.MustCompile(`<span class="[a-zA-Z0-9 -]+">|</span>`)

var lineEnds = regexp.MustCompile(`\s*(</?(?:p|h[1-6]|hr|ul|ol|li|table|thead|tbody|tr|td|th|blockquote|div|pre)\b[^>]*>)\s*`)
var lastBreak = regexp.MustCompile(`(?:<br>\s*)+(</(?:p|li)>)`)
var inParagraph = regexp.MustCompile(`(?s)<p>(<div class="codehilite"(?:[^/]|/[^d])*</div>|</div></div>)</p>`)

// alike leaves out what makes no difference to a reader: which part of highlighted code is
// in which span, line ends between blocks, and a break at the end of a paragraph. Zulip
// also has paragraphs around the end of a block in a quote, which browsers have to repair.
func alike(s string) string {
	s = highlighted.ReplaceAllStringFunc(s, func(block string) string {
		return block[:len("<pre><span></span>")] + spans.ReplaceAllString(block[len("<pre><span></span>"):], "")
	})
	s = lastBreak.ReplaceAllString(lineEnds.ReplaceAllString(s, "$1"), "$1")
	return inParagraph.ReplaceAllString(s, "$1")
}
