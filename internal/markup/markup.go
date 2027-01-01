// Adapted from Zulip: zerver/lib/topic_link_util.py, zerver/lib/mention.py,
// zerver/lib/url_encoding.py, zerver/lib/markdown/fenced_code.py and
// zerver/lib/message.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go.

// Package markup writes the text of messages in Zulip's kind of Markdown.
package markup

import (
	"fmt"
	"regexp"
	"strings"
)

// MaxContent is how many characters a message can have.
const MaxContent = 10000

// Content shortens a message that is too long.
func Content(text string) string { return Cut(text, MaxContent, "\n[message truncated]") }

// Cut shortens text to a number of characters, and ends it with mark if it did.
func Cut(text string, limit int, mark string) string {
	if all := []rune(text); len(all) > limit {
		return string(all[:limit-len([]rune(mark))]) + mark
	}
	return text
}

// Person names someone without notifying them.
func Person(id int64, name string) string { return fmt.Sprintf("@_**%s|%d**", name, id) }

var breaksLinks = regexp.MustCompile("[`>*&\\[\\]]|\\$\\$")

// Channel is a link to a channel.
func Channel(id int64, name string) string {
	if breaksLinks.MatchString(name) {
		return fmt.Sprintf("[#%s](#narrow/channel/%s)", Label(name), ChannelInHash(id, name))
	}
	return "#**" + name + "**"
}

var labels = strings.NewReplacer("`", "&#96;", ">", "&gt;", "*", "&#42;", "&", "&amp;", "$$", "&#36;&#36;", "[", "&#91;", "]", "&#93;")

// Label keeps a name from ending the label of a link.
func Label(name string) string { return labels.Replace(name) }

// ChannelInHash is a channel in an address.
func ChannelInHash(id int64, name string) string {
	return fmt.Sprintf("%d-%s", id, InHash(strings.ReplaceAll(name, " ", "-")))
}

// InHash writes text for the part of an address after #, in Zulip's way.
func InHash(text string) string {
	var out strings.Builder
	for _, b := range []byte(text) {
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_' || b == '~' {
			out.WriteByte(b)
		} else {
			fmt.Fprintf(&out, ".%02X", b)
		}
	}
	return out.String()
}

var fences = regexp.MustCompile("(?m)^ {0,3}(`{3,})")

// Quote puts text in a quotation that it can't end by itself.
func Quote(text string) string {
	// Markdown takes these for the end of a line too, and leaves out the last two: without
	// them, a line can begin with a fence that didn't before.
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x02", "", "\x03", "").Replace(text)
	length := 3
	for _, found := range fences.FindAllStringSubmatch(text, -1) {
		length = max(length, len(found[1])+1)
	}
	fence := strings.Repeat("`", length)
	return fence + "quote\n" + text + "\n" + fence
}
