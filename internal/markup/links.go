// Adapted from Zulip: zerver/lib/markdown/__init__.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"
)

// Zulip's list, without file.
const schemes = "http https ftp mid bitcoin geo hansoft im irc ircs magnet mailto matrix obsidian mms news nntp openpgp4fpr " +
	"sip sms smsto ssh tel urn webcal wtai xmpp zotero asanadesktop"

// safe tells whether a browser may follow this address: one of those above, or a page here.
func safe(s string) bool {
	if len(s) > 2048 || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "/\\")
	}
	name, _, _ := strings.Cut(s, ":")
	return strings.HasPrefix(s, "#") || scheme.MatchString(s) && has(schemes, strings.ToLower(name))
}

var titleRE = regexp.MustCompile(` +(?:"([^"]*)"|'([^']*)')$`)

// explicit reads [label](address "title") at the start of a text.
func (p *parser) explicit(s string) (label, address, title string, size int) {
	depth, j := 0, 0
	for ; j < len(s); j++ {
		if s[j] == '[' {
			depth++
		} else if s[j] == ']' {
			depth--
		}
		if depth == 0 {
			break
		}
	}
	p.work += j
	p.check(0)
	if j+1 >= len(s) || s[j+1] != '(' {
		return
	}
	label = s[1:j]
	start := j + 2
	depth = 0
	var quote byte
	single := false
	for i := start; i < len(s); i++ {
		c := s[i]
		p.work++
		single = single || c == '\''
		if c == '\n' {
			break
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '<':
			quote = '>'
		case '"', '\'':
			if s[i-1] == ' ' {
				quote = c
			}
		case '(':
			depth++
		case ')':
			if depth > 0 && !single {
				titled := false
				if s[i-1] == '"' {
					p.work += i - start
					p.check(0)
					titled = titleRE.MatchString(s[start:i])
				}
				if !titled {
					depth--
					continue
				}
			}
			address = strings.TrimSpace(s[start:i])
			if m := titleRE.FindStringSubmatch(address); m != nil {
				title = m[1] + m[2]
				address = strings.TrimSuffix(address, m[0])
			}
			if strings.HasPrefix(address, "<") && strings.HasSuffix(address, ">") {
				address = address[1 : len(address)-1]
			}
			return label, complete(address), title, i + 1
		}
	}
	return
}

// complete adds what is missing at the start of an address.
func complete(s string) string {
	s = strings.ReplaceAll(html.UnescapeString(s), " ", "%20")
	if len(s) > 1 {
		s = strings.TrimSuffix(s, "#")
	}
	path, _, _ := strings.Cut(s, "?")
	path, _, _ = strings.Cut(path, "#")
	switch {
	case scheme.MatchString(s):
	case strings.HasPrefix(s, "//"):
		return "http:" + s
	case strings.Contains(path, "@"):
		return "mailto:" + s
	case !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "#"):
		return "http://" + s
	}
	return s
}

var scheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
var domainWithScheme = regexp.MustCompile(`^(?:https?|hansoft|obsidian|zotero|asanadesktop)://[\pL\pN_.:@-]+`)
var domain = regexp.MustCompile(`^(?:[\pL\pN_-]+\.)+[a-z]+`)
var email = regexp.MustCompile(`^[\pL\pN_.-]+@[\pL\pN_.-]+\.[\pL\pN_]+`)

// ends tells whether an address can end here: only punctuation is left before a space.
func ends(s string) bool {
	s = strings.TrimLeft(s, `!:;?),.'">`)
	r, _ := utf8.DecodeRuneInString(s)
	return s == "" || unicode.IsSpace(r)
}

// path is the size of the shortest path or query, with parentheses in pairs, after which
// an address can end.
func path(s string) int {
	if s == "" || s[0] != '/' && (s[0] != '?' || len(s) == 1 || strings.ContainsAny(s[1:2], ") \"\n\t")) {
		return 0
	}
	depth := 0
	for i := 1; i <= len(s); i++ {
		if depth == 0 && (i == len(s) || strings.IndexByte("!:;?),.'\"> \n\t", s[i]) >= 0) && ends(s[i:]) {
			return i
		}
		if i == len(s) || s[i] == '"' || s[i] == 2 || s[i] == ' ' || s[i] == '\n' || s[i] == ')' && depth == 0 || depth > 7 {
			break
		}
		if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			depth--
		}
	}
	return 0
}

// bare is the size of an address without any markup at the start of a text.
func bare(s string) int {
	if all := domainWithScheme.FindString(s); all != "" {
		for i := strings.Index(all, "//") + 3; i <= len(all); i++ {
			if n := path(s[i:]); n > 0 {
				return i + n
			}
			if (i == len(all) || strings.IndexByte(":.", s[i]) >= 0) && ends(s[i:]) {
				return i
			}
		}
	}
	for host := domain.FindString(s); host != ""; {
		dot := strings.LastIndexByte(host, '.')
		tld := host[dot+1:]
		if _, known := publicsuffix.PublicSuffix(tld); known && !has("java md mov py zip", tld) {
			if n := path(s[len(host):]); n > 0 {
				return len(host) + n
			}
			if ends(s[len(host):]) {
				return len(host)
			}
		}
		if dot = strings.LastIndexByte(host[:dot], '.'); dot < 0 {
			break
		}
		host = host[:strings.LastIndexByte(host, '.')]
	}
	if n := len(email.FindString(s)); n > 0 && ends(s[n:]) {
		return n
	}
	return 0
}

func (p *parser) link(n *node, s string, pass int, candidate match) int {
	var label, address, title string
	size := 0
	switch pass {
	case 5:
		label, address, title, size = p.explicit(s)
	case 6:
		size = bare(s)
		label, address = s[:size], complete(s[:size])
	case 7:
		size = candidate.size
		label, address = s[:size], candidate.href
	}
	if size == 0 || len(title) > 2048 {
		return 0
	}
	if p.Organization != "" && strings.HasPrefix(address, strings.TrimRight(p.Organization, "/")+"/#") {
		address = address[strings.Index(address, "#"):]
	}
	if !safe(address) {
		return 0
	}
	if strings.HasSuffix(address, ".png") || strings.HasSuffix(address, ".mp4") {
		n.media = true
	}
	a := p.add(n, "a", "href", address)
	if title != "" {
		a.attrs = append(a.attrs, "title", title)
	}
	if strings.TrimSpace(label) == "" {
		label = address
	}
	p.finish(a, label, true)
	return size
}

var linkedMessage = regexp.MustCompile(`^(.*)@([0-9]{1,18})$`)

func (p *parser) channel(n *node, name string) {
	name, topic, topical := strings.Cut(name, ">")
	message := ""
	if m := linkedMessage.FindStringSubmatch(topic); m != nil {
		topic, message = m[1], m[2]
	}
	if p.requests != nil {
		p.requests.Channels = append(p.requests.Channels, ChannelLink{name, topic})
	}
	c := p.Channels[name]
	if c.ID <= 0 || topic != "" && c.OnlyUnnamed {
		return
	}
	href := "/#narrow/channel/" + ChannelInHash(int64(c.ID), name)
	label := "#" + name
	class := "stream"
	if topical {
		class = "stream-topic"
		href += "/topic/" + InHash(topic)
		label += " > " + topic
		if message != "" {
			class = "message-link"
			href += "/near/" + message
		} else if with := c.With[topic]; with > 0 {
			href += "/with/" + strconv.Itoa(with)
		}
	}
	if !safe(href) {
		return
	}
	a := p.add(n, "a", "class", class)
	a.channel = c.ID
	if message == "" {
		a.attrs = append(a.attrs, "data-stream-id", strconv.Itoa(c.ID))
	}
	a.attrs = append(a.attrs, "href", href)
	p.text(a, label)
	if topical && topic == "" {
		p.text(p.add(a, "em"), "general chat")
	}
	if message != "" {
		p.text(a, " @ 💬")
	}
}

type match struct {
	size int
	href string
}

var variable = regexp.MustCompile(`\{([A-Za-z_]\w*)\}`)

func templateOK(re *regexp.Regexp, s string) bool {
	for _, v := range variable.FindAllStringSubmatch(s, -1) {
		if re.SubexpIndex(v[1]) < 0 {
			return false
		}
	}
	return !strings.ContainsAny(variable.ReplaceAllString(s, ""), "{}")
}

// Resolve overlaps in the order supplied. Captures cannot change URL syntax.
func (p *parser) matches(s string) map[int]match {
	if len(p.rules) == 0 {
		return nil
	}
	out := map[int]match{}
	occupied := make([]bool, len(s))
	for i, r := range p.rules {
		p.work += len(s) * len(r.String())
		p.check(0)
	next:
		for _, loc := range r.FindAllStringSubmatchIndex(s, 2001) {
			p.matchCount++
			if p.matchCount > 2000 {
				panic(ErrLimit)
			}
			start, end := loc[0], loc[1]
			if strings.ContainsAny(s[start:end], "\x02\x03") {
				continue // a finished piece isn't text
			}
			if end == start {
				panic(ErrInvalid)
			}
			for _, used := range occupied[start:end] {
				if used {
					continue next
				}
			}
			tmpl := p.Linkifiers[i].Template
			var b strings.Builder
			prev := 0
			for _, idx := range variable.FindAllStringSubmatchIndex(tmpl, -1) {
				b.WriteString(tmpl[prev:idx[0]])
				j := 2 * r.SubexpIndex(tmpl[idx[2]:idx[3]])
				if loc[j] >= 0 {
					b.WriteString(strings.ReplaceAll(url.QueryEscape(s[loc[j]:loc[j+1]]), "+", "%20"))
				}
				if b.Len() > 2048 {
					continue next
				}
				prev = idx[1]
			}
			b.WriteString(tmpl[prev:])
			if !safe(b.String()) {
				continue
			}
			for j := start; j < end; j++ {
				occupied[j] = true
			}
			out[start] = match{end - start, b.String()}
		}
	}
	return out
}
