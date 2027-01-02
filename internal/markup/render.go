// Adapted from Zulip: zerver/lib/markdown/__init__.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
)

type User struct {
	ID       int
	Name     string
	Inactive bool
}

type ChannelInfo struct {
	ID          int
	OnlyUnnamed bool           // the channel has only the topic without a name
	With        map[string]int // a message in each topic, which finds the topic after it moved
}

// Linkifier templates use {name} for a named capture. Earlier rules win.
type Linkifier struct{ Pattern, Template string }

// Supply only destinations visible to the sender. Omit ambiguous names from ByName.
type Options struct {
	ByName       map[string]User
	ByID         map[int]User
	Groups       map[string]int
	Channels     map[string]ChannelInfo
	Organization string
	Emoticons    bool
	Linkifiers   []Linkifier
	Emoji        map[string]string  // the address of each own emoji by its name
	Pictures     map[string]Picture // by the part of their address after Uploads
}

type ChannelLink struct{ Name, Topic string }

type Requests struct {
	People, Groups []string
	IDs            []int
	Channels       []ChannelLink
	Emoji          []string
	Files          []string // the part of addresses after Uploads
}

type Result struct {
	HTML, Text                          string
	People, Groups, Channels            map[int]bool
	StreamWildcard, TopicWildcard, Safe bool
	Links                               []string // those to other sites that can have a preview
}

type node struct {
	indented, entity    bool
	quotes              bool // are escaped too
	line                int  // First source line of the containing block.
	tag, value          string
	attrs               []string
	children            []*node
	notify, math, media bool
	channel             int
	formula             *mathNode // of a math node, with the source in value
	shown               *uploaded // of a picture node
}

type parser struct {
	stash []*node
	ctx   context.Context
	line  int
	Options
	result              Result
	requests            *Requests
	count, work, quoted int
	matchCount          int
	rules               Rules
	math                mathLimit
	mathBytes           int
}

var ErrLimit = errors.New("markup limit exceeded")
var ErrInvalid = errors.New("invalid markup data")

func (p *parser) check(depth int) {
	if depth > 32 || p.count > 20000 || p.work > 20000000 {
		panic(ErrLimit)
	}
	if err := p.ctx.Err(); err != nil {
		panic(err)
	}
}

func (p *parser) add(n *node, tag string, a ...string) *node {
	p.count++
	p.check(0)
	c := &node{line: p.line, tag: tag, attrs: a}
	n.children = append(n.children, c)
	return c
}

func (p *parser) text(n *node, s string) {
	if s != "" {
		p.add(n, "").value = s
	}
}

// RequestsFor collects references in source order, including silent mentions.
// The caller can resolve them in one batch before rendering.
func RequestsFor(ctx context.Context, s string) (Requests, error) {
	var q Requests
	_, err := render(ctx, s, Options{}, &q)
	if err != nil {
		return Requests{}, err
	}
	return q, nil
}

// Render returns no HTML or notifications on failure. Safe describes the
// completed rendering. The caller still has to authorize delivery.
func Render(ctx context.Context, s string, o Options) (Result, error) { return render(ctx, s, o, nil) }
func render(ctx context.Context, s string, o Options, q *Requests) (out Result, err error) {
	defer func() {
		if x := recover(); x != nil {
			out = Result{}
			switch x {
			case ErrLimit, ErrInvalid, context.Canceled, context.DeadlineExceeded:
				err = x.(error)
			default:
				panic(x)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if len(s) > 40000 || utf8.RuneCountInString(s) > MaxContent || len(o.Linkifiers) > 32 {
		return Result{}, ErrLimit
	}
	p := parser{ctx: ctx, math: mathLimit{mathTime, mathWait}, Options: o, requests: q, result: Result{People: map[int]bool{}, Groups: map[int]bool{}, Channels: map[int]bool{}}}
	p.check(0)
	p.rules, err = CompileRules(o.Linkifiers)
	if err != nil {
		return Result{}, err
	}
	root := &node{tag: "root"}
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "�").Replace(strings.ToValidUTF8(s, "�"))
	p.line = 1
	p.blocks(root, p.prepare(s), 0)
	p.showPictures(root)
	p.result.Links = outside(root)
	var b, t strings.Builder
	p.write(root, "", 0, false, false, &b, &t)
	p.check(0)
	p.result.HTML = b.String()
	p.result.Text = t.String()
	p.result.Safe = true
	return p.result, nil
}

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var number = regexp.MustCompile("^[0-9]+$")
var language = regexp.MustCompile("^[a-zA-Z0-9_+#. -]{1,64}$")

func has(set, s string) bool {
	return s != "" && !strings.Contains(s, " ") && strings.Contains(" "+set+" ", " "+s+" ")
}

func allowed(parent, tag string) bool {
	if tag == "picture" {
		return has("root div li p h1 h2 h3 h4 h5 h6 th td strong em del a", parent)
	}
	if tag == "" {
		return parent != "br" && parent != "hr" && parent != "img"
	}
	switch parent {
	case "":
		return tag == "root"
	case "ul", "ol":
		return tag == "li"
	case "table":
		return tag == "thead" || tag == "tbody"
	case "thead", "tbody":
		return tag == "tr"
	case "tr":
		return tag == "td" || tag == "th"
	case "pre":
		return tag == "span" || tag == "code"
	case "code":
		return tag == "span"
	case "span":
		return tag == "span" || tag == "math"
	case "time", "br", "hr", "img":
		return false
	}
	if parent == "p" && tag == "div" {
		return true
	}
	if has("root div blockquote li", parent) && has("p h1 h2 h3 h4 h5 h6 hr ul ol table blockquote div pre", tag) {
		return true
	}
	return has("p h1 h2 h3 h4 h5 h6 li th td strong em del a", parent) && has("br em strong del code span time a img", tag)
}

var tokens = func() map[string]bool {
	m := map[string]bool{"hll": true}
	for _, s := range chroma.StandardTypes {
		if s != "" {
			m[s] = true
		}
	}
	return m
}()

func valid(tag, k, v string) bool {
	if len(v) > 2048 || strings.ContainsAny(v, "\x00\r\n") || !utf8.ValidString(v) {
		return false
	}
	switch tag + "/" + k {
	case "th/style", "td/style":
		return v == "text-align: center;" || v == "text-align: left;" || v == "text-align: right;"
	case "a/href":
		return safe(v)
	case "span/title", "span/aria-label":
		return names[strings.ReplaceAll(v, " ", "_")] != ""
	case "img/src":
		return ownEmoji.MatchString(v)
	case "img/class":
		return v == "emoji"
	case "img/alt":
		return emojiName.FindString(v) == v
	case "img/title":
		return v != ""
	case "a/title":
		return v != ""
	case "a/class":
		return v == "stream" || v == "stream-topic" || v == "message-link"
	case "span/class":
		return tokens[v] || v == "katex-display" || v == "katex" || v == "katex-mathml" || v == "tex-error" || canonical[strings.TrimPrefix(v, "emoji emoji-")] != "" && strings.HasPrefix(v, "emoji emoji-") || hasMentionClass(v)
	case "span/role":
		return v == "img"
	case "span/data-user-id":
		return v == "*" || number.MatchString(v)
	case "span/data-user-group-id", "ol/start", "a/data-stream-id":
		return number.MatchString(v)
	case "div/class":
		return v == "spoiler-block" || v == "spoiler-header" || v == "spoiler-content" || v == "codehilite"
	case "div/aria-hidden":
		return v == "true"
	case "div/data-code-language":
		return language.MatchString(v)
	case "time/datetime":
		t, e := time.Parse(time.RFC3339, v)
		return e == nil && utcString(t) == v
	}
	return false
}

func hasMentionClass(s string) bool {
	switch strings.TrimSuffix(s, " silent") {
	case "user-mention", "user-group-mention", "user-mention channel-wildcard-mention", "topic-mention":
		return true
	}
	return false
}

func (p *parser) write(n *node, parent string, d int, link, quote bool, b, t *strings.Builder) {
	p.check(d)
	tag := n.tag
	if tag == "span" && parent == "span" && (len(n.attrs) != 2 || !tokens[n.attrs[1]] && n.attrs[1] != "katex" && n.attrs[1] != "katex-mathml") {
		panic(ErrInvalid)
	}
	if len(n.attrs)%2 != 0 || !allowed(parent, tag) || link && tag == "a" {
		panic(ErrInvalid)
	}
	if tag == "picture" {
		if n.shown == nil {
			panic(ErrInvalid)
		}
		n.shown.write(b)
		return
	}
	if tag == "math" {
		if n.formula == nil || parent != "span" {
			panic(ErrInvalid)
		}
		n.formula.write(b)
		t.WriteString("$$" + n.value + "$$")
		if b.Len() > 524288 {
			panic(ErrLimit)
		}
		return
	}
	if tag == "" {
		if len(n.value) > 524288 {
			panic(ErrLimit)
		}
		if n.entity && entity.FindString(n.value) == n.value {
			b.WriteString(n.value)
		} else if n.quotes {
			b.WriteString(escapeAll.Replace(n.value))
		} else {
			b.WriteString(escape.Replace(n.value))
		}
		t.WriteString(n.value)
	} else {
		if n.channel > 0 {
			p.result.Channels[n.channel] = true
		}
		if tag != "root" {
			b.WriteString("<" + tag)
			for i := 0; i < len(n.attrs); i += 2 {
				k, v := n.attrs[i], n.attrs[i+1]
				for j := 0; j < i; j += 2 {
					if n.attrs[j] == k {
						panic(ErrInvalid)
					}
				}
				if !valid(tag, k, v) {
					panic(ErrInvalid)
				}
				b.WriteString(" " + k + "=\"" + strings.ReplaceAll(escape.Replace(v), "\"", "&quot;") + "\"")
				id, _ := strconv.Atoi(v)

				if n.notify && !quote {
					if k == "class" && v == "topic-mention" {
						p.result.TopicWildcard = true
					}
					switch k {
					case "data-user-group-id":
						p.result.Groups[id] = true
					case "data-user-id":
						switch v {
						case "*":
							p.result.StreamWildcard = true

						default:
							p.result.People[id] = true
						}
					}
				}
			}
			b.WriteByte('>')
		}

		var content strings.Builder
		index := 1
		if tag == "ol" && len(n.attrs) > 0 {
			index, _ = strconv.Atoi(n.attrs[1])
		}
		for i, c := range n.children {
			var part strings.Builder
			p.write(c, tag, d+1, link || tag == "a", quote || tag == "blockquote", b, &part)
			text := part.String()
			switch tag {
			case "root":
				// Collapse quoted replies, including their attribution, in the text preview.
				if c.tag == "blockquote" && len(n.children) > 1 {
					if i >= 2 && n.children[i-2].tag == "blockquote" {
						continue
					}
					if i == 2 && attribution(n.children[0]) {
						content.Reset()
					}
					text = "[…]"
				}
				if c.tag == "p" && c.media {
					text += "\n"
				}
				if i > 0 && c.tag == "" {
					previous := n.children[i-1]
					reply := i >= 3 && (n.children[i-3].tag == "blockquote" || attribution(n.children[i-3]))
					if previous.spoiler() || previous.tag == "blockquote" && !reply {
						text = ""
					}
				}
			case "ol":
				if c.tag != "li" {
					continue
				}
				if content.Len() > 0 {
					content.WriteByte('\n')
				}
				text = strconv.Itoa(index) + ". " + strings.ReplaceAll(strings.Trim(text, "\n"), "\n\n", "\n")
				index++
			case "li":
				if c.tag == "ol" {
					text = "\n  " + strings.ReplaceAll(text, "\n", "\n  ")
				}
			}
			content.WriteString(text)
		}
		text := content.String()
		if n.math {
			text = "$$" + text + "$$"
		}
		if tag == "blockquote" {
			var lines []string
			for _, line := range strings.Split(text, "\n") {
				if line != "" {
					lines = append(lines, "> "+line)
				}
			}
			text = strings.Join(lines, "\n") + "\n"
		}
		if tag == "span" && len(n.attrs) > 3 && n.attrs[0] == "aria-label" {
			text = ""
			for _, hex := range strings.Split(strings.TrimPrefix(n.attrs[3], "emoji emoji-"), "-") {
				v, _ := strconv.ParseInt(hex, 16, 32)
				text += string(rune(v))
			}
		}
		if tag == "img" {
			text = n.attrs[1]
		}
		if tag == "div" && len(n.attrs) > 0 {
			switch n.attrs[1] {
			case "spoiler-header":
				text = strings.TrimSpace(text)
				if text != "" {
					text += " "
				}
			case "spoiler-content":
				text = "(…)\n"
			}
		}
		t.WriteString(text)
		if tag != "root" && tag != "br" && tag != "hr" && tag != "img" {
			b.WriteString("</" + tag + ">")
		}
	}
	if b.Len() > 524288 {
		panic(ErrLimit)
	}
}

func (n *node) spoiler() bool {
	return n.tag == "div" && len(n.attrs) > 1 && n.attrs[1] == "spoiler-block"
}

func attribution(n *node) bool {
	if n.tag != "p" || len(n.children) != 4 {
		return false
	}
	who, where := n.children[0], n.children[2]
	return who.tag == "span" && len(who.attrs) > 1 && who.attrs[1] == "user-mention silent" && where.tag == "a" && len(where.attrs) > 1 && strings.HasPrefix(where.attrs[1], "#narrow/") && strings.Contains(where.attrs[1], "/near/") && n.children[3].value == ":"
}
