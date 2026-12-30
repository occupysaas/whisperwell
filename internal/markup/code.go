// Adapted from Zulip: zerver/lib/markdown/fenced_code.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

func (p *parser) code(n *node, lang, options string, lines []string) {
	box := p.add(n, "div", "class", "codehilite")
	pre := p.add(box, "pre")
	p.add(pre, "span")
	code := p.add(pre, "code")
	for i, s := range lines {
		lines[i] = strings.TrimRight(s, " \t")
	}
	src := strings.Trim(strings.Join(lines, "\n"), "\n") + "\n"
	high := map[int]bool{}
	if m := highlightLines.FindStringSubmatch(options); m != nil {
		for _, v := range strings.Fields(m[1]) {
			i, _ := strconv.Atoi(v)
			high[i] = true
		}
	}
	line := 1
	target := code
	emit := func(class, value string) {
		for value != "" {
			if high[line] && target == code {
				target = p.add(code, "span", "class", "hll")
			}
			part, rest, br := strings.Cut(value, "\n")
			if br {
				part += "\n"
			}
			p.codeToken(target, class, part)
			value = rest
			if br {
				line++
				target = code
			}
		}
	}
	key := strings.ToLower(lang)
	display := lang
	if lexer := lexers.Get(key); key != "" && lexer != nil {
		display = lexer.Config().Name
	}
	// Zulip's legacy Python and mixed PHP fixture names.
	switch key {
	case "text":
		display = "Text only"
	case "py2":
		display = "Python 2.x"
	case "css+php", "html+php", "xml+php":
		display = strings.ToUpper(key)
	case "javascript+php":
		display = "JavaScript+PHP"
	}
	if language.MatchString(display) {
		box.attrs = append(box.attrs, "data-code-language", display)
	}
	if lang == "" && (strings.HasPrefix(src, "#!") || strings.HasPrefix(src, ":::")) && strings.Contains(lines[0], "python") {
		key = "python"
	}
	if key == "" {
		emit("", src)
		return
	}
	if key == "py2" {
		key = "python"
	}
	if strings.HasSuffix(key, "+php") {
		key = "php"
	}
	lexer := lexers.Get(key)
	if lexer == nil {
		emit("", src)
		return
	}
	it, e := lexer.Tokenise(nil, src)
	if e != nil {
		panic(ErrInvalid)
	}
	var previous string
	for tok := it(); tok != chroma.EOF; tok = it() {
		p.check(0)
		class := chroma.StandardTypes[tok.Type]
		if tok.Value == "" {
			continue
		}
		if previous == "def" && tok.Value == " " {
			class = "w"
		}
		previous = tok.Value

		emit(class, tok.Value)
	}
}

var highlightLines = regexp.MustCompile(`^\s*hl_lines=["']([0-9 ]+)["']\s*$`)

func (p *parser) codeToken(code *node, class, value string) {
	if value == "" {
		return
	}
	if class == "" {
		p.text(code, value)
		return
	}
	// Pygments joins adjacent tokens of the same class.
	if len(code.children) > 0 {
		last := code.children[len(code.children)-1]
		if last.tag == "span" && last.attrs[1] == class {
			last.children[0].value += value
			return
		}
	}
	p.text(p.add(code, "span", "class", class), value)
}
