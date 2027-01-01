// Adapted from Zulip: zerver/data_import/slack_message_conversion.py and zerver/webhooks/slack_incoming/view.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Code keeps its text, and mentions have numbers.

package slackexport

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/occupysaas/whisperwell/internal/markup"
)

var (
	angled = regexp.MustCompile(`<([^<>\n]+)>`)
	code   = regexp.MustCompile("(?s)```.*?```|`[^`\n]+`")
	hidden = regexp.MustCompile("\x00[0-9]+\x00")

	bullet   = regexp.MustCompile(`(?m)^(\s*)[•◦▪]\s*`)
	quoteAll = regexp.MustCompile(`(?m)^>>>`)
	quoteEnd = regexp.MustCompile(`(?m)^(>.*)\n([^>\n])`)
)

// text writes a text in Slack's format as Markdown. mentioned are the people in it.
func (c *converter) text(slack string) (markdown string, mentioned []int64, everyone bool) {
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
			if p := c.people[target[1:]]; p != nil {
				mentioned = append(mentioned, p.id)
				return keep("@**" + p.name + "|" + strconv.FormatInt(p.id, 10) + "**")
			}
			return keep("@" + orElse(label, target[1:]))
		case strings.HasPrefix(target, "#"):
			if p := c.byID[target[1:]]; p != nil && p.channel {
				return keep(markup.Channel(p.id, p.name))
			}
			return keep("#" + orElse(label, target[1:]))
		case target == "!everyone" || target == "!channel" || target == "!here":
			everyone = true
			return keep("@**all**")
		case strings.HasPrefix(target, "!"): // a group or a date
			return keep(orElse(html.UnescapeString(label), target[1:]))
		case strings.HasPrefix(target, "mailto:"):
			return keep(html.UnescapeString(orElse(label, strings.TrimPrefix(target, "mailto:"))))
		}
		target = html.UnescapeString(target)
		if label = html.UnescapeString(label); label == "" || label == target {
			return keep(target)
		}
		return keep("[" + strings.NewReplacer("[", "(", "]", ")").Replace(label) + "](" + strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(target) + ")")
	})
	slack = html.UnescapeString(slack)
	slack = marks(marks(marks(slack, '*', "**"), '~', "~~"), '_', "*")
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

func orElse(text, other string) string {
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

// more is what a message has besides its text: the blocks and attachments of apps.
func (c *converter) more(m *message) string {
	var parts []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	if m.Text == "" {
		for _, b := range m.Blocks {
			switch b.Type {
			case "header":
				add("## " + b.Text.Text)
			case "section":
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
			case "divider":
				add("----")
			case "image":
				add(b.ImageURL)
			}
		}
	}
	for _, a := range m.Attachments {
		if m.Text != "" && a.FromURL != "" && !a.Shared {
			continue // a preview of a link in the text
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
		if len(parts) == before {
			add(a.Fallback)
		}
	}
	return strings.Join(parts, "\n\n")
}
