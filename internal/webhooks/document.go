package webhooks

import (
	"strconv"
	"strings"
	"time"
)

// document writes a text in Atlassian's document format, which Gidora has too, as Markdown.
// What Markdown doesn't have keeps its text.
func document(v value) string { return strings.TrimSpace(blocks(v.parts(), 0)) }

// deepest is how many parts can be inside one another.
const deepest = 30

func (v value) parts() []value {
	if v.at("content").any == nil {
		return nil
	}
	return v.at("content").list()
}

// attribute is one of a part's attributes as text, or empty.
func (v value) attribute(name string) string {
	attributes, _ := v.at("attrs").any.(map[string]any)
	switch x := attributes[name].(type) {
	case string:
		return strings.ReplaceAll(x, "\x00", "")
	case interface{ String() string }: // a number
		return x.String()
	}
	return ""
}

func blocks(all []value, depth int) string {
	if depth > deepest {
		return ""
	}
	var out []string
	add := func(text string) {
		if text = strings.Trim(text, "\n"); strings.TrimSpace(text) != "" {
			out = append(out, text)
		}
	}
	for _, b := range all {
		switch kind := b.at("type").textOr(""); kind {
		case "paragraph":
			add(inline(b.parts()))
		case "heading":
			level, _ := strconv.Atoi(b.attribute("level"))
			add(strings.Repeat("#", min(max(level, 1), 6)) + " " + oneLine(inline(b.parts())))
		case "bulletList", "orderedList", "taskList", "decisionList":
			add(items(b, kind, depth))
		case "codeBlock":
			text := ""
			for _, one := range b.parts() {
				text += one.at("text").textOr("")
			}
			add(fenced(strings.Map(func(r rune) rune {
				if r == '`' || r == '\n' || r == ' ' {
					return -1
				}
				return r
			}, b.attribute("language")), text))
		case "blockquote":
			if text := blocks(b.parts(), depth+1); text != "" {
				add("> " + strings.ReplaceAll(text, "\n", "\n> "))
			}
		case "rule":
			add("---")
		case "table":
			add(table(b))
		case "mediaSingle", "mediaGroup", "media":
			add("*(file)*")
		case "blockCard", "embedCard":
			add(b.attribute("url"))
		case "text", "hardBreak", "mention", "emoji", "inlineCard", "date", "status":
			add(inline([]value{b}))
		default: // a panel, a part that opens, or something new
			add(blocks(b.parts(), depth+1))
		}
	}
	return strings.Join(out, "\n\n")
}

func items(list value, kind string, depth int) string {
	number, err := strconv.Atoi(list.attribute("order"))
	if err != nil {
		number = 1
	}
	var out []string
	for _, item := range list.parts() {
		sign := "* "
		switch {
		case kind == "orderedList":
			sign = strconv.Itoa(number) + ". "
			number++
		case item.attribute("state") == "DONE":
			sign = "* ✔ "
		}
		text := blocks(item.parts(), depth+1)
		if kind == "taskList" || kind == "decisionList" {
			text = inline(item.parts())
		}
		// A list inside of it follows without an empty line.
		text = strings.NewReplacer("\n\n* ", "\n* ", "\n\n1. ", "\n1. ").Replace(text)
		out = append(out, sign+strings.ReplaceAll(text, "\n", "\n"+strings.Repeat(" ", len("* "))))
	}
	return strings.Join(out, "\n")
}

func table(t value) string {
	var out []string
	for i, row := range t.parts() {
		var cells []string
		for _, cell := range row.parts() {
			cells = append(cells, strings.ReplaceAll(oneLine(blocks(cell.parts(), deepest-3)), "|", "¦")) // a table has no other way to show one
		}
		out = append(out, "| "+strings.Join(cells, " | ")+" |")
		if i == 0 {
			out = append(out, "|"+strings.Repeat("---|", len(cells)))
		}
	}
	return strings.Join(out, "\n")
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func inline(all []value) string {
	var out strings.Builder
	for _, p := range all {
		switch p.at("type").textOr("") {
		case "text":
			out.WriteString(marked(p))
		case "hardBreak":
			out.WriteString("\n")
		case "mention":
			out.WriteString("**" + strings.NewReplacer("*", "", "\n", " ").Replace(strings.TrimPrefix(p.attribute("text"), "@")) + "**")
		case "emoji":
			if sign := p.attribute("text"); sign != "" {
				out.WriteString(sign)
			} else {
				out.WriteString(p.attribute("shortName"))
			}
		case "inlineCard":
			out.WriteString(p.attribute("url"))
		case "status":
			out.WriteString(p.attribute("text"))
		case "date":
			if ms, err := strconv.ParseInt(p.attribute("timestamp"), 10, 64); err == nil {
				out.WriteString(time.UnixMilli(ms).UTC().Format(time.DateOnly))
			}
		default:
			out.WriteString(inline(p.parts()))
		}
	}
	return out.String()
}

// marked is a text with what is bold and so on. Spaces stay outside, or Markdown wouldn't see it.
func marked(p value) string {
	text := p.at("text").textOr("")
	inner := strings.TrimSpace(text)
	if inner == "" || p.at("marks").any == nil {
		return text
	}
	start := strings.Index(text, inner)
	before, after := text[:start], text[start+len(inner):]
	signs := map[string]string{"strong": "**", "em": "*", "strike": "~~"}
	link, code := "", false
	for _, m := range p.at("marks").list() {
		kind := m.at("type").textOr("")
		code = code || kind == "code"
		if kind == "link" {
			link = m.attribute("href")
		}
	}
	if code {
		fence := "`"
		for strings.Contains(inner, fence) {
			fence += "`"
		}
		if strings.HasPrefix(inner, "`") || strings.HasSuffix(inner, "`") {
			inner = " " + inner + " "
		}
		inner = fence + inner + fence
	}
	for _, m := range p.at("marks").list() {
		if sign := signs[m.at("type").textOr("")]; sign != "" && !code {
			inner = sign + inner + sign
		}
	}
	if strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "mailto:") {
		if link == inner {
			return text
		}
		inner = "[" + strings.NewReplacer("[", "(", "]", ")").Replace(inner) + "](" + strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(link) + ")"
	}
	return before + inner + after
}
