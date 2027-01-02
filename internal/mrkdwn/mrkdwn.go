// Adapted from Zulip: zerver/data_import/slack_message_conversion.py and zerver/webhooks/slack_incoming/view.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Code keeps its text, and mentions have numbers.

// Package mrkdwn reads the texts of Slack, in the format that it calls mrkdwn, and its blocks.
// It also writes ours in that format.
package mrkdwn

import (
	"encoding/json"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/occupysaas/whisperwell/internal/markup"
)

// Names find who and what a text mentions, by Slack's identifiers.
type Names struct {
	Person, Channel func(id string) (number int64, name string, ok bool)
}

// Message is the part of a message of Slack's that people read.
type Message struct {
	Text        string       `json:"text"`
	Blocks      []Block      `json:"blocks"`
	Attachments []Attachment `json:"attachments"`
}

var (
	angled = regexp.MustCompile(`<([^<>\n]+)>`)
	code   = regexp.MustCompile("(?s)```.*?```|`[^`\n]+`")
	hidden = regexp.MustCompile("\x00[0-9]+\x00")

	emojiName = regexp.MustCompile(`:[a-z0-9_+'-]+:(?::skin-tone-\d:)?`)
	bullet    = regexp.MustCompile(`(?m)^(\s*)[•◦▪]\s*`)
	quoteAll  = regexp.MustCompile(`(?m)^>>>`)
	quoteEnd  = regexp.MustCompile(`(?m)^(>.*)\n([^>\n])`)
)

// Markdown writes a text in Slack's format as Markdown. mentioned are the people in it.
func (c Names) Markdown(slack string) (markdown string, mentioned []int64, everyone bool) {
	slack = strings.ReplaceAll(slack, "\x00", "")
	var kept []string
	keep := func(s string) string {
		kept = append(kept, s)
		return "\x00" + strconv.Itoa(len(kept)-1) + "\x00"
	}
	slack = code.ReplaceAllStringFunc(slack, func(s string) string {
		s = angled.ReplaceAllStringFunc(s, func(a string) string { // addresses are marked in code too
			address, label, both := strings.Cut(a[1:len(a)-1], "|")
			if both {
				return label
			}
			return address
		})
		s = html.UnescapeString(s)
		if inner, ok := strings.CutPrefix(s, "```"); ok {
			inner = strings.Trim(strings.TrimSuffix(inner, "```"), "\n")
			return "\n" + keep("```\n"+inner+"\n```") + "\n"
		}
		return keep(s)
	})
	slack = angled.ReplaceAllStringFunc(slack, func(a string) string {
		target, label, _ := strings.Cut(a[1:len(a)-1], "|")
		switch {
		case strings.HasPrefix(target, "@"):
			if id, name, ok := c.Person(target[1:]); ok {
				mentioned = append(mentioned, id)
				return keep("@**" + name + "|" + strconv.FormatInt(id, 10) + "**")
			}
			return keep("@" + OrElse(label, target[1:]))
		case strings.HasPrefix(target, "#"):
			if id, name, ok := c.Channel(target[1:]); ok {
				return keep(markup.Channel(id, name))
			}
			return keep("#" + OrElse(label, target[1:]))
		case target == "!everyone" || target == "!channel" || target == "!here":
			everyone = true
			return keep("@**all**")
		case strings.HasPrefix(target, "!subteam^") && label == "": // the export has no name for it
			return keep("@" + strings.TrimPrefix(target, "!subteam^"))
		case strings.HasPrefix(target, "!"): // a group or a date
			return keep(OrElse(html.UnescapeString(label), target[1:]))
		case strings.HasPrefix(target, "mailto:"):
			return keep(html.UnescapeString(OrElse(label, strings.TrimPrefix(target, "mailto:"))))
		}
		target = html.UnescapeString(target)
		if label = html.UnescapeString(label); label == "" || label == target {
			return keep(target)
		}
		return keep("[" + strings.NewReplacer("[", "(", "]", ")").Replace(label) + "](" + strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(target) + ")")
	})
	slack = html.UnescapeString(slack)
	slack = marks(marks(marks(slack, '*', "**"), '~', "~~"), '_', "*")
	slack = emojiName.ReplaceAllStringFunc(slack, func(s string) string {
		if ours, _, ok := Emoji(strings.Trim(s, ":")); ok {
			return ":" + ours + ":"
		}
		return s // such as a custom one, or the minutes of a time
	})
	slack = bullet.ReplaceAllString(slack, "$1* ")
	// ">>>" quotes all that follows, and ">" only its own line.
	if m := quoteAll.FindStringIndex(slack); m != nil {
		slack = slack[:m[0]] + "> " + strings.ReplaceAll(strings.TrimLeft(slack[m[1]:], " "), "\n", "\n> ")
	}
	slack = quoteEnd.ReplaceAllString(slack, "$1\n\n$2")
	for hidden.MatchString(slack) { // a label can have code inside
		slack = hidden.ReplaceAllStringFunc(slack, func(s string) string {
			n, _ := strconv.Atoi(strings.Trim(s, "\x00"))
			return kept[n]
		})
	}
	return strings.Trim(slack, "\n"), mentioned, everyone
}

// OrElse is text, or other if there is none.
func OrElse(text, other string) string {
	if text == "" {
		return other
	}
	return text
}

// marks replaces Slack's sign around a text. Slack's don't work inside a word: before and
// after them is a space, a sign, or the end of a line.
func marks(text string, mark rune, with string) string {
	runes := []rune(text)
	beside := func(at int, not ...*unicode.RangeTable) bool {
		if at < 0 || at == len(runes) || runes[at] == '\n' || runes[at] == 0 {
			return true
		}
		r := runes[at]
		return r != mark && r != '`' && r != '@' && r != '\\' && !unicode.In(r, not...) && unicode.In(r, unicode.P, unicode.Zs, unicode.S)
	}
	var out strings.Builder
	for i := 0; i < len(runes); i++ {
		if runes[i] != mark || !beside(i-1, unicode.Pf, unicode.Pe) {
			out.WriteRune(runes[i])
			continue
		}
		end := i + 1
		for end < len(runes) && runes[end] != mark && runes[end] != '\n' {
			end++
		}
		inner := string(runes[i+1 : min(end, len(runes))])
		if end < len(runes) && runes[end] == mark && strings.TrimSpace(inner) != "" && beside(end+1, unicode.Pi, unicode.Ps) {
			out.WriteString(with + inner + with)
			i = end
			continue
		}
		// Without an end, what was looked at can't have one either.
		out.WriteString(string(runes[i:end]))
		i = end - 1
	}
	return out.String()
}

// Escape writes a text so that Slack's format takes it as it is.
func Escape(text string) string { return escape.Replace(text) }

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// slack writes a formatted text in Slack's older format, which text reads.
func (r *rich) slack() string {
	var b strings.Builder
	for n := range r.Elements {
		b.WriteString(r.Elements[n].slack())
	}
	inner := b.String()
	switch r.Type {
	case "text":
		inner = escape.Replace(r.Text)
	case "link":
		inner = "<" + escape.Replace(r.URL) + "|" + escape.Replace(OrElse(r.Text, r.URL)) + ">"
	case "user":
		return "<@" + r.User + ">"
	case "channel":
		return "<#" + r.Channel + ">"
	case "broadcast":
		return "<!" + r.Range + ">"
	case "usergroup":
		return "<!subteam^" + r.Group + ">"
	case "date":
		return escape.Replace(r.Fallback)
	case "emoji":
		return ":" + r.Name + ":"
	case "rich_text_preformatted":
		return "```" + inner + "```\n"
	case "rich_text_quote":
		return "&gt; " + strings.ReplaceAll(inner, "\n", "\n&gt; ") + "\n"
	case "rich_text_section":
		return strings.TrimRight(inner, " ") + "\n"
	case "rich_text_list":
		b.Reset()
		for n := range r.Elements {
			sign := "* "
			if r.List == "ordered" {
				sign = strconv.Itoa(n+1) + ". "
			}
			b.WriteString(strings.Repeat("  ", min(max(r.Indent, 0), 10)) + sign + strings.TrimSpace(r.Elements[n].slack()) + "\n")
		}
		return b.String()
	}
	if strings.TrimSpace(inner) != "" && r.Type != "rich_text" {
		for _, style := range []struct {
			on   bool
			mark string
		}{{r.Code, "`"}, {r.Strike, "~"}, {r.Italic, "_"}, {r.Bold, "*"}} {
			if style.on {
				core := strings.TrimSpace(inner) // Slack's marks stand right beside a text
				at := strings.Index(inner, core)
				inner = inner[:at] + style.mark + core + style.mark + inner[at+len(core):]
			}
		}
	}
	return inner
}

// blocks are what Slack shows of an app's message. Its text is only for notifications then,
// and is left out. other says that a block is of a kind that isn't known here.
func (m *Message) blocks() (parts []string, app, other bool) {
	add := func(s string) { parts = append(parts, s) }
	for _, b := range m.Blocks {
		app = app || b.Type != "rich_text"
		switch b.Type {
		case "rich_text":
			r := rich{Type: b.Type}
			for _, raw := range b.Elements {
				var one rich
				if json.Unmarshal(raw, &one) == nil {
					r.Elements = append(r.Elements, one)
				}
			}
			add(r.slack())
		case "header":
			add("*" + b.Text.Text + "*")
		case "section", "markdown":
			add(b.Text.Text)
			for _, f := range b.Fields {
				add(f.Text)
			}
		case "context":
			for _, e := range b.Elements {
				var words string
				if jsonText(e, &words) {
					add(words)
				}
			}
		case "image":
			add("<" + b.ImageURL + "|" + escape.Replace(OrElse(OrElse(b.Text.Text, b.AltText), "picture")) + ">")
		case "divider", "actions", "input":
		default:
			other = true
		}
	}
	return parts, app, other
}

// What Lost says of blocks with something to click.
const (
	lostBlocks  = "blocks of the type "
	LostActions = lostBlocks + "actions"
	LostBeside  = "buttons and pictures beside a section"
)

// Lost names what Whole leaves out, each kind once, and not more than twenty.
func (m *Message) Lost() (all []string) {
	add := func(what string) {
		if len(all) < 20 && !slices.Contains(all, what) {
			all = append(all, what)
		}
	}
	look := func(blocks []Block) {
		for _, b := range blocks {
			switch b.Type {
			case "rich_text", "header", "section", "markdown", "context", "image", "divider":
			default:
				add(lostBlocks + b.Type)
			}
			if len(b.Accessory) > 0 && string(b.Accessory) != "null" {
				add(LostBeside)
			}
			for _, e := range b.Elements {
				var words string
				if b.Type == "context" && !jsonText(e, &words) {
					add("pictures in a context block")
				}
			}
		}
	}
	look(m.Blocks)
	for _, a := range m.Attachments {
		look(a.Blocks)
		if len(a.Actions) > 0 {
			add("buttons of attachments")
		}
	}
	return all
}

// Preview says whether this only previews a link in the message's text.
func (a *Attachment) Preview(text string) bool { return text != "" && a.FromURL != "" && !a.Shared }

// Whole is a message with its blocks and attachments, in Slack's format.
func (m *Message) Whole() string {
	var parts []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	blocks, app, other := m.blocks()
	shown := strings.TrimSpace(strings.Join(blocks, "")) != ""
	if !shown || !app || other {
		add(m.Text)
	}
	if app || m.Text == "" {
		for _, b := range blocks {
			add(b)
		}
	}
	for _, a := range m.Attachments {
		if a.Preview(m.Text) {
			continue
		}
		before := len(parts)
		add(a.Pretext)
		if a.Title != "" && a.TitleLink != "" {
			add("<" + a.TitleLink + "|" + a.Title + ">")
		} else {
			add(a.Title)
		}
		add(a.Text)
		for _, f := range a.Fields {
			add("*" + f.Title + "*\n" + plain(f.Value))
		}
		add(a.ImageURL)
		for _, b := range a.Blocks {
			inner, _, _ := (&Message{Blocks: []Block{b}}).blocks()
			for _, s := range inner {
				add(s)
			}
		}
		if len(parts) == before {
			add(a.Fallback)
		}
	}
	return strings.Join(parts, "\n\n")
}

// Pieces divides a text that is too long for one message, at the end of a line if it can.
func Pieces(text string) (all []string) { return PiecesOf(text, markup.MaxContent) }

// PiecesOf is Pieces for a place with room for fewer characters.
func PiecesOf(text string, most int) (all []string) {
	runes := []rune(text)
	if len(runes) <= most {
		return []string{text}
	}
	room := most - 20 // for the signs around code that is divided
	fenced := false
	for len(runes) > room {
		end := room
		for _, sign := range []rune{'\n', ' '} {
			if at := lastRune(runes[:room], sign); at > room/2 {
				end = at
				break
			}
		}
		piece := string(runes[:end])
		runes = runes[end:]
		if fenced {
			piece = "```\n" + strings.TrimLeft(piece, "\n")
		}
		if fenced = strings.Count(piece, "```")%2 == 1; fenced {
			piece += "\n```"
		}
		all = append(all, piece)
	}
	rest := string(runes)
	if fenced {
		after, ended := strings.CutPrefix(strings.TrimLeft(rest, "\n"), "```")
		if rest = "```\n" + strings.TrimLeft(rest, "\n"); ended {
			rest = strings.TrimLeft(after, "\n") // the code was over already
		}
	}
	if strings.TrimSpace(rest) == "" {
		return all
	}
	return append(all, rest)
}

func lastRune(in []rune, r rune) int {
	for n := len(in) - 1; n >= 0; n-- {
		if in[n] == r {
			return n
		}
	}
	return -1
}

type words struct {
	Text string `json:"text"`
}

// UnmarshalJSON also takes a text alone.
func (w *words) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, &w.Text) == nil {
		return nil
	}
	type plain words
	if json.Unmarshal(data, (*plain)(w)) != nil {
		*w = words{} // something newer
	}
	return nil
}

// Block is a part of an app's message.
type Block struct {
	Type     string            `json:"type"`
	Text     words             `json:"text"`
	Fields   []words           `json:"fields"`
	Elements []json.RawMessage `json:"elements"`
	ImageURL string            `json:"image_url"`
	AltText  string            `json:"alt_text"`
	// Accessory is a button or picture beside the text.
	Accessory json.RawMessage `json:"accessory"`
}

// Attachment is an older one.
type Attachment struct {
	Fallback  string  `json:"fallback"`
	Pretext   string  `json:"pretext"`
	Title     string  `json:"title"`
	TitleLink string  `json:"title_link"`
	Text      string  `json:"text"`
	FromURL   string  `json:"from_url"`
	Blocks    []Block `json:"blocks"`
	Shared    bool    `json:"is_share"` // a message that someone passed on
	ImageURL  string  `json:"image_url"`
	// Actions are older buttons.
	Actions []json.RawMessage `json:"actions"`
	Fields  []struct {
		Title string          `json:"title"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

// rich is a part of a formatted text. It nests.
type rich struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	URL      string `json:"url"`
	User     string `json:"user_id"`
	Channel  string `json:"channel_id"`
	Name     string `json:"name"`
	Range    string `json:"range"`
	Group    string `json:"usergroup_id"`
	Fallback string `json:"fallback"`
	List     string `json:"style"` // "ordered", or an object with the style of a text
	Indent   int    `json:"indent"`
	Bold     bool
	Italic   bool
	Strike   bool
	Code     bool
	Elements []rich `json:"elements"`
}

// UnmarshalJSON reads style, which can be two things.
func (r *rich) UnmarshalJSON(data []byte) error {
	type same rich
	var with struct {
		*same
		Style json.RawMessage `json:"style"`
	}
	with.same = (*same)(r)
	if err := json.Unmarshal(data, &with); err != nil {
		return err
	}
	var style struct{ Bold, Italic, Strike, Code bool }
	if json.Unmarshal(with.Style, &r.List) != nil && json.Unmarshal(with.Style, &style) == nil {
		r.Bold, r.Italic, r.Strike, r.Code = style.Bold, style.Italic, style.Strike, style.Code
	}
	return nil
}

func jsonText(raw json.RawMessage, into *string) bool {
	var w words
	if json.Unmarshal(raw, &w) != nil {
		return false
	}
	*into = w.Text
	return w.Text != ""
}

// plain is a text or a number as text.
func plain(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

var (
	aMention = regexp.MustCompile(`([@#])\*\*([^*|]+)(\|\d+)?\*\*`)
	aLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// Topic makes a name for a topic from the text of a message: a name has no formatting. It can
// still be too long.
func Topic(text string) string {
	text = aLink.ReplaceAllString(aMention.ReplaceAllString(text, "$1$2"), "$1")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || r >= 0xfdd0 && r < 0xfdf0 || r&0xfffe == 0xfffe {
			return ' '
		}
		return r
	}, strings.NewReplacer("**", "", "~~", "", "`", "").Replace(text))
	return strings.Join(strings.Fields(text), " ")
}
