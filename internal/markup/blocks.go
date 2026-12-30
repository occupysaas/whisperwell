// Adapted from Zulip: zerver/lib/markdown/__init__.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"regexp"
	"strconv"
	"strings"
)

func (p *parser) wrap(n *node, lines []string, d int) {
	if n.tag == "blockquote" {
		p.quoted++
		defer func() { p.quoted-- }()
	}
	p.text(n, "\n")
	p.blocks(n, lines, d+1)
	if len(n.children) > 1 {
		p.text(n, "\n")
	}
}

var heading = regexp.MustCompile(`^(#{1,6})\s(.*?)#*$`)
var bullet = regexp.MustCompile(`^ ?(?:[-*+]|([0-9]+)\.) +(.*)`)
var rule = regexp.MustCompile(`^ {0,3}(?:(?:- {0,2}){3,}|(?:\* {0,2}){3,}|(?:_ {0,2}){3,}) *$`)
var quoteLine = regexp.MustCompile(`^ {0,3}> ?`)
var placeholder = regexp.MustCompile("^\x02([0-9]+)\x03$")

func last(n *node) *node {
	for i := len(n.children) - 1; i >= 0; i-- {
		if n.children[i].tag != "" {
			return n.children[i]
		}
	}
	return nil
}
func (p *parser) separate(n *node) {
	if len(n.children) > 0 && n.children[len(n.children)-1].tag != "" {
		if last(n).indented {
			p.text(n, "\n")
		}
		p.text(n, "\n")
	}
}
func (p *parser) blocks(n *node, l []string, d int) {
	p.check(d)
	start := p.line
	defer func() { p.line = start }()
	end := start + len(l)
	for len(l) > 0 {
		if l[0] == "" {
			l = l[1:]
			continue
		}
		p.line = end - len(l)
		i := 1
		for i < len(l) && l[i] != "" {
			i++
		}
		if strings.HasPrefix(l[0], "    ") && !(last(n) != nil && has("ol ul", last(n).tag)) {
			i = 1
			for i < len(l) && (strings.HasPrefix(l[i], "    ") || l[i] == "") {
				i++
			}
		}
		p.block(n, l[:i], d, false)
		l = l[i:]
	}
}

func (p *parser) block(n *node, l []string, d int, tight bool) {
	p.check(d)
	for len(l) > 0 {
		s := l[0]
		prev := last(n)
		if prev != nil && has("ul ol", prev.tag) && strings.HasPrefix(s, "  ") {
			li := last(prev)
			if !strings.HasPrefix(s, "    ") {
				p.loosen(li)
			}
			p.blocks(li, dedent(l, 2), d+1)
			if c := last(li); c != nil && has("blockquote ul ol p div", c.tag) {
				p.separate(li)
			}
			return
		}
		if !tight {
			p.separate(n)
		}
		if strings.HasPrefix(s, "    ") {
			i := 1
			for i < len(l) && (l[i] == "" || strings.HasPrefix(l[i], "    ")) {
				i++
			}
			p.code(n, "", "", dedent(l[:i], 4))
			last(n).indented = true
			l = l[i:]
			if len(l) > 0 {
				p.text(n, "\n\n")
			}
			continue
		}
		if p.table(n, l, d) {
			return
		}
		split := -1
		var h []string
		for i, v := range l {
			if strings.HasPrefix(v, "#") {
				h = heading.FindStringSubmatch(v)
				if h != nil {
					split = i
					break
				}
			}
			if split < 0 && rule.MatchString(v) {
				split = i
			}
		}
		if split >= 0 {
			if split > 0 {
				p.block(n, l[:split], d+1, tight)
				p.separate(n)
			}
			if h != nil {
				p.inline(p.add(n, "h"+strconv.Itoa(len(h[1]))), strings.TrimSpace(h[2]), d, false)
			} else {
				p.add(n, "hr")
			}
			l = l[split+1:]
			continue
		}
		if m := bullet.FindStringSubmatch(s); m != nil {
			tag := "ul"
			if m[1] != "" {
				tag = "ol"
			}
			list := prev
			loose := prev != nil && prev.tag == tag
			if loose {
				p.loosen(last(list))
				if n.children[len(n.children)-1].tag == "" {
					n.children = n.children[:len(n.children)-1]
				}
			} else {
				list = p.add(n, tag)
				if tag == "ol" && m[1] != "1" {
					list.attrs = []string{"start", m[1]}
				}
				p.text(list, "\n")
			}
			// Without an empty line before, another kind of list is text.
			same := func(s string) bool {
				other := bullet.FindStringSubmatch(s)
				return other != nil && (other[1] == "") == (m[1] == "")
			}
			for len(l) > 0 {
				i := 1
				for i < len(l) && !same(l[i]) {
					i++
				}
				li := p.add(list, "li")
				body := []string{bullet.FindStringSubmatch(l[0])[2]}
				for j := 1; j < i; j++ {
					if strings.HasPrefix(l[j], "  ") && bullet.MatchString(l[j][2:]) {
						if loose {
							p.wrap(li, body, d)
						} else {
							p.block(li, body, d+1, true)
						}
						body = dedent(l[j:i], 2)
						loose = false
						break
					}
					body = append(body, l[j])
				}
				if loose {
					p.wrap(li, body, d)
				} else {
					p.block(li, body, d+1, true)
					if c := last(li); c != nil && has("blockquote ul ol p div", c.tag) {
						p.separate(li)
					}
				}
				p.text(list, "\n")
				l = l[i:]
				loose = false
			}
			return
		}
		q := -1
		for i, v := range l {
			if quoteLine.MatchString(v) {
				if q < 0 {
					q = i
				}
				if strings.TrimSpace(quoteLine.ReplaceAllString(v, "")) != "" {
					break
				}
			} else if q >= 0 {
				break
			}
			if i == len(l)-1 {
				q = -1
			}
		}
		if q >= 0 {
			if q > 0 {
				p.block(n, l[:q], d+1, tight)
				if !tight {
					p.separate(n)
				}
			} else if tight {
				p.text(n, "\n")
			}
			body := make([]string, len(l)-q)
			for i, v := range l[q:] {
				body[i] = quoteLine.ReplaceAllString(v, "")
			}
			p.wrap(p.add(n, "blockquote"), body, d)
			return
		}
		if m := placeholder.FindStringSubmatch(s); len(l) == 1 && m != nil {
			i, _ := strconv.Atoi(m[1])
			n.children = append(n.children, p.stash[i])
			return
		}
		a := n
		if !tight {
			a = p.add(n, "p")
		}
		p.inline(a, strings.TrimLeft(strings.Join(l, "\n"), " "), d, false)
		return
	}
}
func dedent(l []string, w int) []string {
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = strings.TrimPrefix(v, "    "[:w])
	}
	return out
}
func (p *parser) loosen(li *node) {
	if len(li.children) == 0 || li.children[0].value == "\n" {
		return
	}
	old := li.children
	li.children = nil
	p.text(li, "\n")
	i := 0
	for i < len(old) && !has("ul ol blockquote div p h1 h2 h3 h4 h5 h6 hr table", old[i].tag) {
		i++
	}
	p.add(li, "p").children = old[:i]
	if i < len(old) {
		p.text(li, "\n")
		li.children = append(li.children, old[i:]...)
		return
	}
	p.text(li, "\n")
}

var divider = regexp.MustCompile(`^[-: |]+$`)

// closing is where code that began with this many backticks ends, or 0.
func closing(s string, ticks int) int {
	for i := 0; i < len(s); {
		k := strings.IndexByte(s[i:], '`')
		if k < 0 {
			break
		}
		i += k
		end := len(s) - len(strings.TrimLeft(s[i:], "`"))
		if end-i == ticks {
			return end
		}
		i = end
	}
	return 0
}

func cells(s string) []string {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "|"), "|")
	start := 0
	var row []string
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '`': // nothing in code separates cells
			w := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
			i += w - 1
			if end := closing(s[i+1:], w); end > 0 {
				i += end
			}
		case '|':
			if i == 0 || s[i-1] != '\\' {
				row = append(row, s[start:i])
				start = i + 1
			}
		}
	}
	return append(row, s[start:])
}
func (p *parser) table(n *node, l []string, d int) bool {
	if len(l) < 2 || !strings.Contains(l[0], "|") || !divider.MatchString(l[1]) || !strings.Contains(l[1], "-") {
		return false
	}
	cols := cells(l[1])
	if len(cols) != len(cells(l[0])) {
		return false
	}
	table := p.add(n, "table")
	p.text(table, "\n")
	for _, part := range []string{"thead", "tbody"} {
		section := p.add(table, part)
		p.text(section, "\n")
		rows, tag := l[:1], "th"
		if part == "tbody" {
			rows = l[2:]
			tag = "td"
			if len(rows) == 0 {
				rows = []string{""}
			}
		}
		for _, line := range rows {
			row := p.add(section, "tr")
			p.text(row, "\n")
			values := cells(line)
			if len(values)*2+p.count > 20000 {
				panic(ErrLimit)
			}
			for i, col := range cols {
				a := p.add(row, tag)
				col = strings.TrimSpace(col)
				align := ""
				if strings.HasPrefix(col, ":") {
					align = "left"
				}
				if strings.HasSuffix(col, ":") {
					if align != "" {
						align = "center"
					} else {
						align = "right"
					}
				}
				if align != "" {
					a.attrs = []string{"style", "text-align: " + align + ";"}
				}
				if i < len(values) {
					p.inline(a, strings.TrimSpace(values[i]), d, false)
				}
				p.text(row, "\n")
			}
			p.text(section, "\n")
		}
		p.text(table, "\n")
	}
	return true
}
