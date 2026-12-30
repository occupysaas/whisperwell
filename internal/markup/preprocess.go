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

var fence = regexp.MustCompile("^(`{3,}|~{3,}) *\\{?\\.?([\\w#+.-]*)( +[^`~]*)?\\}?$")
var marker = regexp.MustCompile(`^ *([*+-]|\p{Nd}\.) +.*`)

func (p *parser) save(n *node) string {
	p.stash = append(p.stash, n)
	return "\x02" + strconv.Itoa(len(p.stash)-1) + "\x03"
}
func (p *parser) prepare(s string) []string {
	var lines []string
	var stack []string
	code := 0
	prev := ""
	for _, line := range strings.Split(strings.NewReplacer("\x02", "", "\x03", "").Replace(s), "\n") {
		if len(lines) > 0 && prev != "" && code == 0 {
			a, b := marker.FindStringSubmatch(prev), marker.FindStringSubmatch(line)
			if b != nil && (a == nil || strings.HasSuffix(a[1], ".") != strings.HasSuffix(b[1], ".")) {
				lines = append(lines, "")
			}
		}
		prev = line
		if m := fence.FindStringSubmatch(line); m != nil {
			if i := len(stack) - 1; i >= 0 && stack[i] == m[1] && m[2] == "" {
				stack = stack[:i]
				if code > len(stack) {
					code = 0
				}
			} else {
				stack = append(stack, m[1])
				if code == 0 && m[2] != "quote" && m[2] != "quoted" {
					code = len(stack)
				}
			}
		}
		var b strings.Builder
		col := 0
		for _, r := range line {
			if r == '\t' {
				w := 4 - col%4
				b.WriteString("    "[:w])
				col += w
			} else {
				b.WriteRune(r)
				col++
			}
		}
		line = b.String()
		if strings.Trim(line, " ") == "" {
			line = ""
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "")
	return p.fences(&lines, nil, 0)
}

// Each nested handler consumes through its own closing fence.
func (p *parser) fences(lines *[]string, open []string, d int) []string {
	p.check(d)
	var out []string
	for len(*lines) > 0 {
		line := (*lines)[0]
		*lines = (*lines)[1:]
		if open != nil && strings.TrimRight(line, " ") == open[1] {
			break
		}
		if open == nil || has("quote quoted spoiler", open[2]) {
			if m := fence.FindStringSubmatch(line); m != nil {
				quote := has("quote quoted", m[2])
				if quote {
					p.quoted++ // also for a spoiler inside
				}
				body := p.fences(lines, m, d+1)
				if quote {
					p.quoted--
				}
				if len(body) == 0 {
					continue
				}
				out = append(out, "")
				var root node
				switch m[2] {
				case "quote", "quoted":
					for _, v := range body {
						out = append(out, "> "+v)
					}
				case "spoiler":
					box := p.add(&root, "div", "class", "spoiler-block")
					p.wrap(p.add(box, "div", "class", "spoiler-header"), []string{strings.TrimSpace(m[3])}, d)
					p.wrap(p.add(box, "div", "class", "spoiler-content", "aria-hidden", "true"), body, d)
				case "math", "tex", "latex":
					a := p.add(&root, "p")
					a.math = true
					p.text(a, strings.Join(body, "\n"))
				default:
					p.code(&root, m[2], m[3], body)
				}
				if len(root.children) > 0 {
					out = append(out, p.save(root.children[0]))
				}
				out = append(out, "")
				continue
			}
		}
		out = append(out, line)
	}
	return out
}
