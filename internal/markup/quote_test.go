package markup

import (
	"context"
	"strings"
	"testing"
)

// A mention in a quote notifies nobody, so nothing in the text may end the quote.
func TestQuoteHolds(t *testing.T) {
	for _, start := range []string{"", "\x02", "\x03", "\x02\x03", "`\x02", "\r", " \x02", "\x01", "\v", "\u2028", "\t", "\ufeff", "\u200b"} {
		for _, fence := range []string{"```", "````", "~~~", "```\x02", "`\x03``"} {
			text := "a\n" + start + fence + "\n@**all**"
			done, err := Render(context.Background(), Quote(text), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(done.HTML, "@all") || !strings.HasSuffix(done.HTML, "</blockquote>") {
				t.Errorf("%q leaves its quote: %s", text, done.HTML)
			}
		}
	}
}
