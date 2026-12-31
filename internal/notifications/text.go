package notifications

import (
	"strings"

	"github.com/occupysaas/whisperwell/internal/markup"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// mostText is how much of one message an email shows.
const mostText = 2000

// plain is a message as text with line breaks, up to a limit. What a spoiler hides
// stays hidden.
func plain(page string) string {
	text := []rune(textOnly(page))
	if len(text) > mostText {
		return strings.TrimSpace(string(text[:mostText-1])) + "…"
	}
	return string(text)
}

func textOnly(page string) string {
	root, err := html.Parse(strings.NewReader(markup.WithoutMath(page)))
	if err != nil {
		return ""
	}
	var out strings.Builder
	line := func() {
		if s := out.String(); s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteByte('\n')
		}
	}
	var walk func(n *html.Node, exact bool)
	walk = func(n *html.Node, exact bool) {
		if n.Type == html.TextNode {
			text := n.Data
			if !exact {
				text = strings.Join(strings.Fields(" "+text+" "), " ")
				if text == "" {
					text = " "
				} else {
					if strings.TrimLeft(n.Data, " \t\r\n") != n.Data {
						text = " " + text
					}
					if strings.TrimRight(n.Data, " \t\r\n") != n.Data {
						text += " "
					}
				}
				if s := out.String(); s == "" || strings.HasSuffix(s, "\n") || strings.HasSuffix(s, " ") {
					text = strings.TrimLeft(text, " ")
				}
			}
			out.WriteString(text)
			return
		}
		class, alt := "", ""
		for _, a := range n.Attr {
			switch a.Key {
			case "class":
				class = " " + a.Val + " "
			case "alt":
				alt = a.Val
			}
		}
		if strings.Contains(class, " spoiler-content ") {
			line()
			out.WriteString("…\n")
			return
		}
		block := false
		switch n.DataAtom {
		case atom.Head, atom.Script, atom.Style:
			return
		case atom.Br:
			out.WriteByte('\n')
			return
		case atom.Img:
			out.WriteString(alt)
			return
		case atom.P, atom.Div, atom.Li, atom.Tr, atom.Pre, atom.Blockquote, atom.Ul, atom.Ol, atom.Table, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Hr:
			block = true
			line()
		}
		if n.DataAtom == atom.Li {
			out.WriteString("- ")
		}
		if n.DataAtom == atom.Td || n.DataAtom == atom.Th {
			defer out.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, exact || n.DataAtom == atom.Pre)
		}
		if block {
			line()
		}
	}
	walk(root, false)
	return strings.TrimSpace(out.String())
}
