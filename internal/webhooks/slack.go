// Adapted from Zulip: zerver/webhooks/slack_incoming/view.py and
// zerver/data_import/slack_message_conversion.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Parts of a message that
// it doesn't know are left out, and the rest is still sent. Every link with a protocol works.

package webhooks

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// slack reads a message in the format of Slack's incoming webhooks, which many tools send.
func slack(p value) (topic, text string, err error) {
	defer shaped(&err)
	topic = strings.TrimLeft(p.at("channel").textOr(""), "@#")
	var parts []string
	if blocks := p.at("blocks"); blocks.some() {
		for _, block := range blocks.list() {
			if block.at("type").text() == "rich_text" {
				// Its formatting isn't Markdown. Tools send the same as text.
				parts = []string{p.at("text").textOr("")}
				break
			}
			parts = append(parts, slackBlock(block))
		}
	}
	if attachments := p.at("attachments"); attachments.some() {
		if len(parts) == 0 {
			parts = append(parts, p.at("text").textOr("")) // attachments only add to it
		}
		for _, one := range attachments.list() {
			parts = append(parts, slackAttachment(one))
		}
	}
	text = joined(parts, "\n\n")
	if text == "" && p.at("text").some() {
		text = strings.TrimSpace(p.at("icon_emoji").textOr("") + " " + p.at("text").text())
	}
	return topic, slackMarks(strings.TrimSpace(slackLinks(text))), nil
}

// joined puts the parts that aren't empty after each other.
func joined(parts []string, between string) string {
	var all []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			all = append(all, part)
		}
	}
	return strings.Join(all, between)
}

func slackBlock(b value) string {
	switch b.at("type").text() {
	case "context":
		var parts []string
		if b.at("elements").some() {
			for _, e := range b.at("elements").list() {
				if e.at("type").text() == "image" {
					parts = append(parts, slackImage(e))
				} else {
					parts = append(parts, e.at("text").text())
				}
			}
		}
		return joined(parts, "\n\n")
	case "divider":
		return "----"
	case "header":
		return "## " + b.at("text", "text").text()
	case "image":
		if b.at("title").some() {
			if address, ok := link(b.at("image_url")); ok {
				return "[" + b.at("title", "text").text() + "](" + address + ")"
			}
		}
		return slackImage(b)
	case "section":
		var parts []string
		if b.at("text").some() {
			parts = append(parts, b.at("text", "text").text())
		}
		if a := b.at("accessory"); a.some() && a.at("type").text() == "image" {
			parts = append(parts, slackImage(a))
		}
		if b.at("fields").some() {
			fields := b.at("fields").list()
			if len(fields) == 1 {
				parts = append(parts, fields[0].at("text").text())
			} else {
				// Slack shows two columns. A table can't have new lines or pipes in it.
				table := "| | |\n|-|-|\n"
				for i := 0; i < len(fields); i += 2 {
					cells := []string{"", ""}
					for j := range min(2, len(fields)-i) {
						cells[j] = strings.NewReplacer("\n", " ", "|", " ").Replace(slackLinks(fields[i+j].at("text").text()))
					}
					table += "| " + cells[0] + " | " + cells[1] + " |\n"
				}
				parts = append(parts, table)
			}
		}
		return joined(parts, "\n\n")
	}
	return "" // buttons, videos and others that a message here can't have
}

func slackImage(e value) string {
	if address, ok := link(e.at("image_url")); ok {
		return "[" + e.at("alt_text").textOr("") + "](" + address + ")"
	}
	return ""
}

// link is an address that people can open.
func link(v value) (string, bool) {
	address, ok := v.any.(string)
	if !ok || strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", false
	}
	u, err := url.Parse(address)
	return address, err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "ftp")
}

func slackAttachment(a value) string {
	var parts []string
	if a.at("title").some() {
		title := a.at("title").text()
		if address, ok := link(a.at("title_link")); ok {
			title = "[" + title + "](" + address + ")"
		}
		parts = append(parts, "## "+title)
	}
	for _, name := range []string{"pretext", "text"} {
		if a.at(name).some() {
			parts = append(parts, a.at(name).text())
		}
	}
	if a.at("fields").some() {
		var fields []string
		for _, f := range a.at("fields").list() {
			title, text := plain(f.at("title")), plain(f.at("value"))
			switch {
			case title != "" && text != "":
				fields = append(fields, "*"+title+"*: "+text)
			case title != "":
				fields = append(fields, "*"+title+"*")
			case text != "":
				fields = append(fields, text)
			}
		}
		parts = append(parts, strings.Join(fields, "\n"))
	}
	if a.at("blocks").some() {
		for _, b := range a.at("blocks").list() {
			parts = append(parts, slackBlock(b))
		}
	}
	if a.at("image_url").some() {
		address, ok := link(a.at("image_url"))
		if !ok {
			address = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}, a.at("image_url").text())
			address = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(address)
		}
		parts = append(parts, "[]("+address+")")
	}
	if a.at("footer").some() {
		parts = append(parts, a.at("footer").text())
	}
	if a.at("ts").some() {
		// Some tools send text, or parts of a second.
		seconds, err := strconv.ParseFloat(plain(a.at("ts")), 64)
		if err != nil || seconds < 0 || seconds > 253402300799 { // the year 9999
			panic(errShape)
		}
		parts = append(parts, "<time:"+time.Unix(int64(seconds), 0).UTC().Format("2006-01-02T15:04:05-07:00")+">")
	}
	return joined(parts, "\n\n")
}

// plain is a text, or a number or a yes or no as text. Tools don't always quote them.
func plain(v value) string {
	switch x := v.any.(type) {
	case nil:
		return ""
	case bool:
		return strconv.FormatBool(x)
	case interface{ String() string }: // a number
		return x.String()
	}
	return v.text()
}

var (
	slackLink = regexp.MustCompile(`<((?:(?:https?|ftp)://[^>|\s]+)|(?:[a-z0-9]+(?:[-.][a-z0-9]+)*\.[a-z]{2,63}(?::[0-9]{1,5})?(?:/[^>|]*)?))(?:\|([^>]*))?>`)
	slackMail = regexp.MustCompile(`<((?:mailto:)?[\w.-]+@[\w.-]+\.\w+)(?:\|[^>]*)?>`)
)

// slackLinks writes Slack's <address|label> as Markdown.
func slackLinks(text string) string {
	text = slackLink.ReplaceAllStringFunc(text, func(whole string) string {
		m := slackLink.FindStringSubmatch(whole)
		if m[2] == "" {
			return m[1]
		}
		return "[" + m[2] + "](" + m[1] + ")"
	})
	return slackMail.ReplaceAllString(text, "$1")
}

// slackMarks writes Slack's *bold*, ~struck~ and _italic_ as Markdown.
func slackMarks(text string) string {
	text = slackMark(text, '*', "**")
	text = slackMark(text, '~', "~~")
	return slackMark(text, '_', "*")
}

// slackMark replaces a mark around a text. Unlike Markdown's, Slack's marks don't work
// inside a word: before and after them is a space, a sign, or the end of a line.
func slackMark(text string, mark rune, with string) string {
	runes := []rune(text)
	beside := func(r rune, not ...*unicode.RangeTable) bool {
		return r != mark && r != '`' && r != '@' && r != '\\' && !unicode.In(r, not...) && unicode.In(r, unicode.P, unicode.Zs, unicode.S)
	}
	// next is where each mark ends, or -1. It's looked up once, from the end, so that a
	// text with thousands of marks takes no longer.
	next := make([]int, len(runes)+1)
	next[len(runes)] = -1
	for i := len(runes) - 1; i >= 0; i-- {
		next[i] = next[i+1]
		if runes[i] == mark {
			next[i] = i
		}
	}
	var b strings.Builder
	for i := 0; i < len(runes); {
		start := -1
		switch {
		case beside(runes[i], unicode.Pf, unicode.Pe) && i+1 < len(runes) && runes[i+1] == mark:
			start = i + 1
		case runes[i] == mark && (i == 0 || runes[i-1] == '\n'):
			start = i
		}
		if start >= 0 {
			end := next[start+1]
			if end > start+1 && (end+1 == len(runes) || runes[end+1] == '\n' || beside(runes[end+1], unicode.Pi, unicode.Ps)) {
				b.WriteString(string(runes[i:start]) + with + string(runes[start+1:end]) + with)
				i = end + 1
				continue
			}
		}
		b.WriteRune(runes[i])
		i++
	}
	return b.String()
}
