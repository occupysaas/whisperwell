// Package search splits visible text and marks matching words.
package search

import (
	"html"
	"net/url"
	"path"
	"strings"
	"unicode"

	h "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/unicode/norm"
)

type Document struct {
	Text        string
	Link, Image bool
}
type piece struct {
	raw        string
	start, end int
}

func parse(page string) (Document, []piece) {
	z := h.NewTokenizer(strings.NewReader(page))
	var b strings.Builder
	var d Document
	var parts []piece
	math, source := false, false // in a formula, and in its source
	for {
		k := z.Next()
		if k == h.ErrorToken {
			break
		}
		raw := string(z.Raw())
		t := z.Token()
		p := piece{raw: raw}
		if t.DataAtom == atom.Math {
			math = k == h.StartTagToken
		}
		if math {
			// Only the source counts, and nothing in it is marked.
			if t.Data == "annotation" && k != h.TextToken {
				source = k == h.StartTagToken
			}
			if source && k == h.TextToken {
				b.WriteString(t.Data)
				p.start, p.end = b.Len(), b.Len()
			}
		} else if k == h.TextToken {
			p.start = b.Len()
			b.WriteString(t.Data)
			p.end = b.Len()
		} else {
			switch t.DataAtom {
			case atom.P, atom.Br, atom.Li, atom.Div, atom.Pre, atom.Tr, atom.Td, atom.Blockquote:
				b.WriteByte(' ')
			case atom.A:
				for _, a := range t.Attr {
					if a.Key == "href" {
						d.Link = true
						if u, err := url.Parse(a.Val); err == nil {
							switch strings.ToLower(path.Ext(u.Path)) {
							case ".jpg", ".jpeg", ".gif", ".png", ".webp", ".avif", ".bmp":
								d.Image = true
							}
						}
					}
				}
			case atom.Img:
				emoji := false
				for _, a := range t.Attr {
					if a.Key == "class" && a.Val == "emoji" {
						emoji = true
					}
				}
				d.Image = d.Image || !emoji
			}
		}
		parts = append(parts, p)
	}
	d.Text = b.String()
	return d, parts
}

func Read(page string) Document { d, _ := parse(page); return d }

func Fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToValidUTF8(s, " ")) {
		if ignored(r) {
			continue
		}
		if unicode.IsSpace(r) {
			r = ' '
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// ignored are marks that people leave out when they write quickly: accents, and
// the points of Hebrew and Arabic. The vowel signs of Hindi are marks too, but
// words differ by them.
func ignored(r rune) bool {
	return unicode.IsMark(r) && unicode.In(r, unicode.Inherited, unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Hebrew, unicode.Arabic, unicode.Thai) ||
		r == '\u00AD' || r == '\u200C' || r == '\u200D'
}

type word struct {
	value      string
	start, end int
}

func words(s string) []word {
	var out []word
	var buf strings.Builder
	start := 0
	flush := func(end int) {
		if buf.Len() > 0 {
			out = append(out, word{buf.String(), start, end})
			buf.Reset()
		}
	}
	var prev rune
	last := 0
	// The last sign of a row begins no pair, so it also counts by itself.
	endRow := func(end int) {
		paired := prev != 0 && start != last
		flush(end)
		if paired {
			out = append(out, word{string(prev), last, end})
		}
		prev = 0
	}
	for i, r := range s {
		if ignored(r) {
			continue
		}
		v := string(r)
		if r < 128 {
			if r >= 'A' && r <= 'Z' {
				v = string(r + 32)
			}
		} else {
			v = Fold(v)
		}
		for _, c := range v {
			pair := c > 127 && unicode.In(c, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai)
			if pair && unicode.IsLetter(c) {
				if prev != 0 {
					if start == last {
						buf.Reset()
					} else {
						flush(i)
					}
					buf.WriteRune(prev)
					start = last
				} else {
					flush(i)
					start = i
				}
				buf.WriteRune(c)
				prev = c
				last = i
				continue
			}
			if prev != 0 {
				endRow(i)
			}
			if unicode.IsLetter(c) || unicode.IsDigit(c) || unicode.IsMark(c) {
				if buf.Len() == 0 {
					start = i
				}
				buf.WriteRune(c)
			} else {
				flush(i)
			}
		}
	}
	endRow(len(s))
	return out
}

func Words(s string) []string {
	var result []string
	for _, w := range words(s) {
		result = append(result, w.value)
	}
	return result
}

// Mark splits each highlight at tag boundaries. Only text nodes are escaped.
func Mark(page string, match func(string) bool) string {
	d, parts := parse(page)
	marks := make([]bool, len(d.Text)+1)
	for _, w := range words(d.Text) {
		if match(w.value) {
			for i := w.start; i < w.end; i++ {
				marks[i] = true
			}
		}
	}
	var b strings.Builder
	for _, p := range parts {
		if p.end == p.start {
			b.WriteString(p.raw)
			continue
		}
		for i := p.start; i < p.end; {
			j := i + 1
			for j < p.end && marks[j] == marks[i] {
				j++
			}
			if marks[i] {
				b.WriteString(`<span class="highlight">`)
			}
			b.WriteString(html.EscapeString(d.Text[i:j]))
			if marks[i] {
				b.WriteString("</span>")
			}
			i = j
		}
	}
	return b.String()
}
