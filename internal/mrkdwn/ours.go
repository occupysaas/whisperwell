package mrkdwn

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/occupysaas/whisperwell/internal/markup"
)

// Ours find Slack's identifiers for who and what one of our texts mentions. The number is 0
// if the text only has the name.
type Ours struct {
	Person, Channel func(number int64, name string) (id string, ok bool)
	// Site stands before the address of something on this server.
	Site string
}

var (
	ourCode     = regexp.MustCompile("(?s)(?:^|\n)(```+|~~~+)[^\n]*\n(.*?)\n?(?:```+|~~~+)(?:\n|$)|`([^`\n]+)`")
	ourLink     = regexp.MustCompile(`!?\[([^\]\n]*)\]\(([^()\s]*(?:\([^()\s]*\)[^()\s]*)*)\)`)
	ourPerson   = regexp.MustCompile(`@_?\*\*([^*\n]+?)(?:\|(\d+))?\*\*`)
	ourChannel  = regexp.MustCompile(`#\*\*([^*>\n]+)(?:>([^*\n]*))?\*\*`)
	ourAddress  = regexp.MustCompile(`\bhttps?://[^\s<>()\x00]+`)
	ourHeading  = regexp.MustCompile(`(?m)^#{1,6} +(.+?) *#*$`)
	ourBullet   = regexp.MustCompile(`(?m)^( *)[*+-] `)
	ourBold     = regexp.MustCompile(`\*\*([^\s*](?:[^\n]*?[^\s*])?)\*\*`)
	ourItalic   = regexp.MustCompile(`(^|[^\w*])\*([^\s*](?:[^*\n]*[^\s*])?)\*`)
	ourStrike   = regexp.MustCompile(`~~([^\s~](?:[^~\n]*[^\s~])?)~~`)
	ourEmoji    = regexp.MustCompile(`:([a-z0-9_+-]+):`)
	ourAnswerTo = regexp.MustCompile(`^\[↩\]\(#narrow/\S+/near/\d+\) `)
)

// AnswerTo is what stands before an answer where there are no topics. Slack writes it without.
func AnswerTo(place string, message int64) string {
	return "[↩](#narrow/" + place + "/near/" + strconv.FormatInt(message, 10) + ") "
}

// Slack writes a text of ours in Slack's format.
func (o Ours) Slack(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(ourAnswerTo.ReplaceAllString(text, ""), "\x00", ""), "\x01", "")
	var kept []string
	keep := func(s string) string {
		kept = append(kept, s)
		return "\x00" + strconv.Itoa(len(kept)-1) + "\x00"
	}
	text = ourCode.ReplaceAllStringFunc(text, func(s string) string {
		m := ourCode.FindStringSubmatch(s)
		if m[1] == "" {
			return keep("`" + escape.Replace(m[3]) + "`")
		}
		before, after := "", ""
		if s[0] == '\n' {
			before = "\n"
		}
		if s[len(s)-1] == '\n' {
			after = "\n"
		}
		return before + keep("```\n"+escape.Replace(m[2])+"\n```") + after
	})
	text = ourPerson.ReplaceAllStringFunc(text, func(s string) string {
		m := ourPerson.FindStringSubmatch(s)
		if m[2] == "" && !strings.HasPrefix(s, "@_") {
			switch m[1] {
			case "all", "everyone", "channel", "stream", "topic":
				return keep("<!channel>")
			}
		}
		number, _ := strconv.ParseInt(m[2], 10, 64)
		if id, ok := o.Person(number, m[1]); ok {
			return keep("<@" + id + ">")
		}
		return "@" + m[1]
	})
	text = ourChannel.ReplaceAllStringFunc(text, func(s string) string {
		m := ourChannel.FindStringSubmatch(s)
		if id, ok := o.Channel(0, m[1]); ok {
			out := keep("<#" + id + "|" + escape.Replace(m[1]) + ">")
			if m[2] != "" {
				out += " > " + m[2]
			}
			return out
		}
		return "#" + s[3:len(s)-2]
	})
	text = ourLink.ReplaceAllStringFunc(text, func(s string) string {
		m := ourLink.FindStringSubmatch(s)
		address := m[2]
		if strings.HasPrefix(address, "#") {
			address = "/" + address
		}
		if strings.HasPrefix(address, "/") {
			address = o.Site + address
		}
		if address == "" {
			return m[1]
		}
		if m[1] == "" {
			return keep("<" + escape.Replace(address) + ">")
		}
		return keep("<" + escape.Replace(address) + "|" + strings.ReplaceAll(escape.Replace(m[1]), "|", "¦") + ">")
	})
	text = ourAddress.ReplaceAllStringFunc(text, func(s string) string {
		end := strings.TrimRight(s, ".,;:!?'\"*~")
		return keep("<"+escape.Replace(end)+">") + s[len(end):]
	})
	text = ourBullet.ReplaceAllString(text, "$1• ")
	text = ourBold.ReplaceAllString(text, "\x01$1\x01")
	text = ourItalic.ReplaceAllString(text, "${1}_${2}_")
	text = ourStrike.ReplaceAllString(text, "~$1~")
	text = ourHeading.ReplaceAllStringFunc(text, func(s string) string {
		return "\x01" + strings.ReplaceAll(ourHeading.FindStringSubmatch(s)[1], "\x01", "") + "\x01"
	})
	text = strings.ReplaceAll(text, "\x01", "*")
	text = ourEmoji.ReplaceAllStringFunc(text, func(s string) string {
		name := strings.Trim(s, ":")
		if code := markup.EmojiCode(name); code != "" {
			return ":" + EmojiName(name, code) + ":"
		}
		return s
	})
	text = escape.Replace(text)
	for hidden.MatchString(text) { // a link can have code in its words
		text = hidden.ReplaceAllStringFunc(text, func(s string) string {
			n, _ := strconv.Atoi(strings.Trim(s, "\x00"))
			return kept[n]
		})
	}
	return text
}

// Answering is the beginning of one of our texts that AnswerTo made, or empty.
func Answering(text string) string { return ourAnswerTo.FindString(text) }
