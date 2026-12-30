// Adapted from Zulip: zerver/lib/markdown/__init__.py and zerver/models/linkifiers.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxRules = 32

type Rules []compiledRule
type compiledRule struct {
	first, next *regexp.Regexp
	template    string
	cost        int
}

// Count repetitions before compiling. Assertions, including word boundaries,
// can succeed without consuming any text.
func complexity(r *syntax.Regexp) (cost int, empty bool) {
	cost = 1
	empty = true
	switch r.Op {
	case syntax.OpLiteral:
		return len(r.Rune), false
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return 1, false
	case syntax.OpAlternate:
		empty = false
	}
	for _, sub := range r.Sub {
		n, e := complexity(sub)
		cost += n
		if r.Op == syntax.OpAlternate {
			empty = empty || e
		} else {
			empty = empty && e
		}
	}
	switch r.Op {
	case syntax.OpQuest, syntax.OpStar:
		empty = true
	case syntax.OpRepeat:
		cost *= max(r.Min, r.Max, 1)
		empty = empty || r.Min == 0
	}
	return min(cost, 1025), empty
}

func pattern(s string) (*regexp.Regexp, int, error) {
	if s == "" {
		return nil, 0, errors.New("This field cannot be blank.")
	}
	if strings.ContainsRune(s, 0) {
		return nil, 0, ErrInvalid
	}
	if len(s) > 512 {
		return nil, 0, ErrLimit
	}
	tree, err := syntax.Parse(s, syntax.Perl)
	if err != nil {
		return nil, 0, fmt.Errorf("Bad regular expression: %s", err)
	}
	cost, empty := complexity(tree)
	if cost > 1024 || tree.MaxCap() > 16 {
		return nil, 0, ErrLimit
	}
	if empty {
		return nil, 0, errors.New("Linkifier pattern may match empty text.")
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, 0, err
	}
	for i, name := range re.SubexpNames() {
		if name != "" && re.SubexpIndex(name) != i {
			return nil, 0, errors.New("Duplicate group name.")
		}
	}
	return re, cost, nil
}

func CompileRules(list []Linkifier) (Rules, error) {
	if len(list) > MaxRules {
		return nil, ErrLimit
	}
	rules := make(Rules, 0, len(list))
	for _, item := range list {
		re, cost, err := pattern(item.Pattern)
		if err != nil {
			return nil, err
		}
		if err = checkTemplate(re, item.Template, "URL template"); err != nil {
			return nil, err
		}
		const before = `[\s\x{85}\pZ'"(,:<]`
		body := "(" + item.Pattern + `)($|[^\pL\pN])`
		first, err := regexp.Compile("(?:^|" + before + ")" + body)
		if err != nil {
			return nil, ErrInvalid
		}
		next, err := regexp.Compile(before + body)
		if err != nil {
			return nil, ErrInvalid
		}
		rules = append(rules, compiledRule{first, next, item.Template, cost})
	}
	return rules, nil
}

const field = `\w+(?:\*|:[1-9][0-9]{0,3})?`

var variable = regexp.MustCompile(`\{([+#./;?&]?)(` + field + `(?:,` + field + `)*)\}`)
var invalidTemplate = errors.New("Invalid URL template.")

func checkTemplate(re *regexp.Regexp, s, kind string) error {
	if len(s) > 2048 {
		return ErrLimit
	}
	if s == "" {
		return errors.New("This field cannot be blank.")
	}
	names := map[string]bool{}
	for _, v := range variable.FindAllStringSubmatch(s, -1) {
		for _, name := range strings.Split(v[2], ",") {
			name, _, _ = strings.Cut(strings.TrimSuffix(name, "*"), ":")
			names[name] = true
		}
	}
	sample := variable.ReplaceAllStringFunc(s, func(expr string) string {
		switch expr[1] {
		case '#', '/', '?', '.', ';', '&':
			return expr[1:2] + "x"
		}
		return "x"
	})
	if strings.ContainsAny(sample, "{}<>\x22\\`|^") {
		return invalidTemplate
	}
	var missing, unused []string
	for name := range names {
		if re.SubexpIndex(name) < 0 {
			missing = append(missing, name)
		}
	}
	for _, name := range re.SubexpNames() {
		if name != "" && !names[name] {
			unused = append(unused, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("Group '%s' in %s is not present in linkifier pattern.", slices.Min(missing), kind)
	}
	if len(unused) > 0 {
		return fmt.Errorf("Group '%s' in linkifier pattern is not present in %s.", slices.Min(unused), kind)
	}
	if !validAddress(html.UnescapeString(sample)) {
		return invalidTemplate
	}
	return nil
}

func validAddress(s string) bool {
	if !safe(s) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https", "ftp":
		return u.Hostname() != ""
	}
	return true
}

func (l Linkifier) Validate(example, reverse string, alts []string) error {
	re, _, err := pattern(l.Pattern)
	if err != nil {
		return err
	}
	if strings.ContainsRune(example, 0) || strings.ContainsRune(reverse, 0) {
		return ErrInvalid
	}
	if len(example) > 2048 || len(reverse) > 2048 || len(alts) > 16 {
		return ErrLimit
	}
	if example == "" && reverse != "" {
		return errors.New("Example text is required when auto-conversion field is set.")
	}
	if example != "" {
		m := re.FindStringSubmatch(example)
		if m == nil {
			return errors.New("Example input does not match the linkifier pattern.")
		}
		if reverse != "" {
			if err := checkReverse(re, m, example, reverse); err != nil {
				return err
			}
		}
	}
	if _, err := CompileRules([]Linkifier{l}); err != nil {
		return err
	}
	for i, s := range alts {
		if s == l.Template {
			return errors.New("An alternative URL template cannot be the same as the URL template.")
		}
		if slices.Contains(alts[:i], s) {
			return errors.New("Alternative URL templates must be unique.")
		}
		if err := checkTemplate(re, s, "alternative URL template"); err != nil {
			return err
		}
	}
	return nil
}

func checkReverse(re *regexp.Regexp, m []string, example, reverse string) error {
	var b strings.Builder
	for len(reverse) > 0 {
		switch {
		case strings.HasPrefix(reverse, "{{"), strings.HasPrefix(reverse, "}}"):
			b.WriteByte(reverse[0])
			reverse = reverse[2:]
		case reverse[0] == '{':
			name, rest, ok := strings.Cut(reverse[1:], "}")
			if !ok {
				return errors.New("Invalid auto-conversion field: missing '}' character.")
			}
			if name == "" {
				return errors.New("Invalid auto-conversion field: empty field name.")
			}
			i := re.SubexpIndex(name)
			if i < 0 {
				return fmt.Errorf("Group '%s' in auto-conversion field is not present in linkifier pattern.", name)
			}
			b.WriteString(m[i])
			reverse = rest
		default:
			b.WriteByte(reverse[0])
			reverse = reverse[1:]
		}
		if b.Len() > len(example) {
			break
		}
	}
	if b.String() != example {
		return errors.New("Example text does not match auto-conversion field.")
	}
	return nil
}

func writeValue(b *strings.Builder, value string, reserved bool) {
	const hex = "0123456789ABCDEF"
	const plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	for i := 0; i < len(value) && b.Len() <= 2048; i++ {
		c := value[i]
		if strings.IndexByte(plain, c) >= 0 || reserved && strings.IndexByte(":/?#[]@!$&'()*+,;=", c) >= 0 {
			b.WriteByte(c)
		} else if reserved && c == '%' && i+2 < len(value) && isHex(value[i+1]) && isHex(value[i+2]) {
			b.WriteString(value[i : i+3])
			i += 2
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// RFC 6570 scalar expressions. Reserved expansion keeps URL punctuation.
func (r compiledRule) expand(s string, loc []int) string {
	var b strings.Builder
	last := 0
	for _, v := range variable.FindAllStringSubmatchIndex(r.template, -1) {
		b.WriteString(r.template[last:v[0]])
		last = v[1]
		op := r.template[v[2]:v[3]]
		prefix, sep := op, op
		switch op {
		case "", "+":
			prefix, sep = "", ","
		case "#":
			sep = ","
		case "?":
			sep = "&"
		}
		for _, spec := range strings.Split(r.template[v[4]:v[5]], ",") {
			name, limit, _ := strings.Cut(strings.TrimSuffix(spec, "*"), ":")
			i := 2 * r.first.SubexpIndex(name)
			if loc[i] < 0 {
				continue
			}
			value := s[loc[i]:loc[i+1]]
			if limit != "" {
				n, _ := strconv.Atoi(limit)
				for j := range value {
					if n == 0 {
						value = value[:j]
						break
					}
					n--
				}
			}
			b.WriteString(prefix)
			prefix = sep
			if op == "?" || op == "&" || op == ";" {
				b.WriteString(name)
				if op != ";" || value != "" {
					b.WriteByte('=')
				}
			}
			writeValue(&b, value, op == "+" || op == "#")
			if b.Len() > 2048 {
				return ""
			}
		}
	}
	b.WriteString(r.template[last:])
	href := html.UnescapeString(b.String())
	if !validAddress(href) || b.Len() > 2048 {
		return ""
	}
	return href
}

func (p *parser) matches(s string) (map[int]match, error) {
	if len(p.rules) == 0 {
		return nil, nil
	}
	out := map[int]match{}
	occupied := make([]bool, len(s))
	for _, r := range p.rules {
		re := r.first
	next:
		for pos := 0; pos < len(s); {
			// A greedy alternative can examine the whole suffix on every search.
			p.work += (len(s) - pos) * r.cost
			if p.work > 20000000 {
				return nil, ErrLimit
			}
			if err := p.ctx.Err(); err != nil {
				return nil, err
			}
			loc := re.FindStringSubmatchIndex(s[pos:])
			if loc == nil {
				break
			}
			p.matchCount++
			if p.matchCount > 2000 {
				return nil, ErrLimit
			}
			start, end := pos+loc[2], pos+loc[3]
			text := s[pos:]
			pos = end // leave the trailing delimiter for the next match
			re = r.next
			if strings.ContainsAny(s[start:end], "\x02\x03") {
				continue
			}
			for _, used := range occupied[start:end] {
				if used {
					continue next
				}
			}
			href := r.expand(text, loc)
			if href == "" {
				continue
			}
			for j := start; j < end; j++ {
				occupied[j] = true
			}
			out[start] = match{end - start, href}
		}
	}
	return out, nil
}

type TopicLink struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

func (r Rules) TopicLinks(ctx context.Context, s string) ([]TopicLink, error) {
	p := parser{ctx: ctx, rules: r}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(s) > MaxContent {
		return nil, ErrLimit
	}
	matches, err := p.matches(s)
	if err != nil {
		return nil, err
	}
	out := []TopicLink{}
	const split = " !;),'\""
	for i := 0; i < len(s); {
		if m, ok := matches[i]; ok {
			out = append(out, TopicLink{s[i : i+m.size], m.href})
			i += m.size
			continue
		}
		if i == 0 || strings.IndexByte(split, s[i-1]) >= 0 {
			end := strings.IndexAny(s[i:], split)
			if end < 0 {
				end = len(s) - i
			}
			n := bare(s[i : i+end])
			label := s[i : i+n]
			if n > 0 {
				href := html.UnescapeString(label)
				if !scheme.MatchString(href) {
					href = "https://" + href
				}
				for j := i; j < i+n; j++ {
					if _, ok := matches[j]; ok {
						n = 0
						break
					}
				}
				if n > 0 && validAddress(href) {
					out = append(out, TopicLink{label, href})
					i += n
					continue
				}
			}
		}
		i++
	}
	return out, nil
}
