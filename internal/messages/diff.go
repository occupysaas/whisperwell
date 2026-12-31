package messages

import (
	"html"
	"strings"

	"github.com/occupysaas/whisperwell/internal/markup"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Compare the words the reader sees. Leave tags out so a change never splits one.
func words(page string) []string {
	z := nethtml.NewTokenizer(strings.NewReader(markup.WithoutMath(page)))
	var text strings.Builder
	for {
		switch z.Next() {
		case nethtml.ErrorToken:
			return strings.Fields(text.String())
		case nethtml.TextToken:
			text.Write(z.Text())
		case nethtml.StartTagToken, nethtml.EndTagToken, nethtml.SelfClosingTagToken:
			switch z.Token().DataAtom {
			case atom.P, atom.Br, atom.Li, atom.Div, atom.Pre, atom.Tr, atom.Td:
				text.WriteByte(' ')
			}
		}
	}
}

func htmlDiff(before, after string) string {
	a, b := words(before), words(after)
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	i, j := len(a), len(b)
	for i > start && j > start && a[i-1] == b[j-1] {
		i--
		j--
	}
	var parts []string
	add := func(words []string, kind string) {
		if len(words) == 0 {
			return
		}
		text := html.EscapeString(strings.Join(words, " "))
		if kind != "" {
			text = `<span class="highlight_text_` + kind + `">` + text + "</span>"
		}
		parts = append(parts, text)
	}
	add(a[:start], "")
	add(a[start:i], "deleted")
	add(b[start:j], "inserted")
	add(b[j:], "")
	return "<div><p>" + strings.Join(parts, " ") + "</p></div>"
}
