// Adapted from Zulip: zerver/lib/markdown/__init__.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go for standalone message rendering.

package markup

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var mention = regexp.MustCompile(`^([@#])(_?)(?:\*\*([^*\n]+)\*\*|\*([^*\n]+)\*)`)

func (p *parser) mention(n *node, m []string, link bool) {
	if m[1] == "#" {
		if !link && m[3] != "" {
			p.channel(n, m[3])
		}
		return
	}
	silent := m[2] != "" || p.quoted > 0
	name := m[3]
	class, key, id := "user-mention", "data-user-id", ""
	switch name {
	case "":
		name = m[4]
		if p.requests != nil {
			p.requests.Groups = append(p.requests.Groups, name)
		}
		if p.Groups[name] <= 0 {
			return
		}
		id = strconv.Itoa(p.Groups[name])
		class = "user-group-mention"
		key = "data-user-group-id"
	case "all", "everyone", "stream", "channel":
		class += " channel-wildcard-mention"
		id = "*"
	case "topic":
		class = "topic-mention"
		key = ""
	default:
		base, num, byID := strings.Cut(name, "|")
		user := p.ByName[name]
		if byID {
			i, e := strconv.Atoi(num)
			if e != nil || i <= 0 || !number.MatchString(num) {
				return
			}
			if p.requests != nil {
				p.requests.IDs = append(p.requests.IDs, i)
			}
			user = p.ByID[i]
			if user.ID != i || base != "" && base != user.Name {
				return
			}
		} else if p.requests != nil {
			p.requests.People = append(p.requests.People, name)
		}
		if len(user.Name) > 1024 {
			panic(ErrLimit)
		}
		if user.ID <= 0 || user.Name == "" || !byID && !strings.EqualFold(user.Name, name) {
			return
		}
		id = strconv.Itoa(user.ID)
		name = user.Name
		silent = silent || user.Inactive
	}
	if silent {
		class += " silent"
	} else {
		name = "@" + name
	}
	a := p.add(n, "span", "class", class)
	a.notify = !silent
	if key != "" {
		a.attrs = append(a.attrs, key, id)
	}
	p.text(a, name)
}

// EmojiPrefix is where the pictures of own emoji are.
const EmojiPrefix = "/user_avatars/1/emoji/images/"

var ownEmoji = regexp.MustCompile(`^` + EmojiPrefix + `[\w-]+(\.\w+)+$`)
var emojiName = regexp.MustCompile(`^:([\w+-]+):`)
var faces = map[string]string{
	":)": "slight_smile", "(:": "slight_smile", ":(": "frown", "<3": "heart", ":|": "neutral", ":/": "confused",
	";)": "wink", ":D": "smile", ":o": "open_mouth", ":O": "open_mouth", ":p": "stuck_out_tongue", ":P": "stuck_out_tongue",
}

const besideFaces = ",.;?!()[] \"'\n\t"

func (p *parser) emoji(n *node, s string, prev byte) int {
	name := ""
	size := 0
	if m := emojiName.FindStringSubmatch(s); m != nil {
		name = m[1]
		size = len(m[0])
		if p.requests != nil {
			p.requests.Emoji = append(p.requests.Emoji, name)
		}
		// An own emoji comes before one of Unicode with the same name.
		if address := p.Emoji[name]; address != "" {
			p.add(n, "img", "alt", m[0], "class", "emoji", "src", address, "title", strings.ReplaceAll(name, "_", " "))
			return size
		}
	}
	if size == 0 && p.Emoticons && strings.IndexByte(besideFaces, prev) >= 0 && len(s) > 1 && (len(s) == 2 || strings.IndexByte(besideFaces, s[2]) >= 0) && faces[s[:2]] != "" {
		name, size = faces[s[:2]], 2
	}
	if s[0] >= 128 || strings.HasPrefix(s[1:], "️⃣") {
		size = picture(s)
		var codes []string
		for _, r := range s[:size] {
			if r != 0xfe0f {
				codes = append(codes, fmt.Sprintf("%04x", r))
			}
		}
		if r, w := utf8.DecodeRuneInString(s); size == w && !unicode.Is(shown, r) {
			return 0
		}
		name = canonical[strings.Join(codes, "-")]
		if name == "" && len(codes) > 1 { // its parts aren't what was meant
			p.text(n, s[:size])
			return size
		}
	}
	code := names[name]
	if code == "" {
		return 0
	}
	label := strings.ReplaceAll(name, "_", " ")
	p.text(p.add(n, "span", "aria-label", label, "class", "emoji emoji-"+code, "role", "img", "title", label), ":"+name+":")
	return size
}

// picture is the size of the sequence of characters that make one picture.
func picture(s string) int {
	size := 0
	for first := true; ; first = false {
		r, w := utf8.DecodeRuneInString(s[size:])
		if !first && w == 0 {
			return size
		}
		size += w
		next, w := utf8.DecodeRuneInString(s[size:])
		flag := r >= 0x1f1e6 && r <= 0x1f1ff
		switch {
		case flag && next >= 0x1f1e6 && next <= 0x1f1ff, next >= 0x1f3fb && next <= 0x1f3ff:
			size += w
		case next == 0xfe0f:
			size += w
			if strings.HasPrefix(s[size:], "\u20e3") {
				size += len("\u20e3")
			}
		default:
			for next >= 0xe0020 && next <= 0xe007f {
				size += w
				next, w = utf8.DecodeRuneInString(s[size:])
			}
		}
		if !strings.HasPrefix(s[size:], "\u200d") || len(s) == size+len("\u200d") {
			return size
		}
		size += len("\u200d")
	}
}

// shown is Unicode 17.0, Emoji_Presentation: characters that are pictures without a
// variation selector.
var shown = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x231a, 0x231b, 1}, {0x23e9, 0x23ec, 1}, {0x23f0, 0x23f0, 1}, {0x23f3, 0x23f3, 1}, {0x25fd, 0x25fe, 1},
		{0x2614, 0x2615, 1}, {0x2648, 0x2653, 1}, {0x267f, 0x267f, 1}, {0x2693, 0x2693, 1}, {0x26a1, 0x26a1, 1},
		{0x26aa, 0x26ab, 1}, {0x26bd, 0x26be, 1}, {0x26c4, 0x26c5, 1}, {0x26ce, 0x26ce, 1}, {0x26d4, 0x26d4, 1},
		{0x26ea, 0x26ea, 1}, {0x26f2, 0x26f3, 1}, {0x26f5, 0x26f5, 1}, {0x26fa, 0x26fa, 1}, {0x26fd, 0x26fd, 1},
		{0x2705, 0x2705, 1}, {0x270a, 0x270b, 1}, {0x2728, 0x2728, 1}, {0x274c, 0x274c, 1}, {0x274e, 0x274e, 1},
		{0x2753, 0x2755, 1}, {0x2757, 0x2757, 1}, {0x2795, 0x2797, 1}, {0x27b0, 0x27b0, 1}, {0x27bf, 0x27bf, 1},
		{0x2b1b, 0x2b1c, 1}, {0x2b50, 0x2b50, 1}, {0x2b55, 0x2b55, 1},
	},
	R32: []unicode.Range32{
		{0x1f004, 0x1f004, 1}, {0x1f0cf, 0x1f0cf, 1}, {0x1f18e, 0x1f18e, 1}, {0x1f191, 0x1f19a, 1}, {0x1f1e6, 0x1f1ff, 1},
		{0x1f201, 0x1f201, 1}, {0x1f21a, 0x1f21a, 1}, {0x1f22f, 0x1f22f, 1}, {0x1f232, 0x1f236, 1}, {0x1f238, 0x1f23a, 1},
		{0x1f250, 0x1f251, 1}, {0x1f300, 0x1f320, 1}, {0x1f32d, 0x1f335, 1}, {0x1f337, 0x1f37c, 1}, {0x1f37e, 0x1f393, 1},
		{0x1f3a0, 0x1f3ca, 1}, {0x1f3cf, 0x1f3d3, 1}, {0x1f3e0, 0x1f3f0, 1}, {0x1f3f4, 0x1f3f4, 1}, {0x1f3f8, 0x1f43e, 1},
		{0x1f440, 0x1f440, 1}, {0x1f442, 0x1f4fc, 1}, {0x1f4ff, 0x1f53d, 1}, {0x1f54b, 0x1f54e, 1}, {0x1f550, 0x1f567, 1},
		{0x1f57a, 0x1f57a, 1}, {0x1f595, 0x1f596, 1}, {0x1f5a4, 0x1f5a4, 1}, {0x1f5fb, 0x1f64f, 1}, {0x1f680, 0x1f6c5, 1},
		{0x1f6cc, 0x1f6cc, 1}, {0x1f6d0, 0x1f6d2, 1}, {0x1f6d5, 0x1f6d8, 1}, {0x1f6dc, 0x1f6df, 1}, {0x1f6eb, 0x1f6ec, 1},
		{0x1f6f4, 0x1f6fc, 1}, {0x1f7e0, 0x1f7eb, 1}, {0x1f7f0, 0x1f7f0, 1}, {0x1f90c, 0x1f93a, 1}, {0x1f93c, 0x1f945, 1},
		{0x1f947, 0x1f9ff, 1}, {0x1fa70, 0x1fa7c, 1}, {0x1fa80, 0x1fa8a, 1}, {0x1fa8e, 0x1fac6, 1}, {0x1fac8, 0x1fac8, 1},
		{0x1facd, 0x1fadc, 1}, {0x1fadf, 0x1faea, 1}, {0x1faef, 0x1faf8, 1},
	},
}

func word(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

var entity = regexp.MustCompile(`^&(?:#[0-9]+|#[xX][\da-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)
var strong = regexp.MustCompile(`^\*\*([^\n]+?)\*\*`)
var triple = regexp.MustCompile(`^\*\*\*([^*^\n]+)\*\*\*`)
var emphasis = regexp.MustCompile(`^\*([^*^\n]+)\*`)
var strike = regexp.MustCompile(`^~~([^~\n]+)~~`)
var formula = regexp.MustCompile(`^\$\$[^\n_$](?:\\\$|[^$\n])*\$\$$?`)

func (p *parser) inline(n *node, s string, d int, link bool) { p.patterns(n, s, d, link, 0) }

// A placeholder stands for one completed subtree. Later delimiters can
// enclose it, but cannot match its contents.
func (p *parser) patterns(n *node, s string, d int, link bool, start int) {
	p.check(d)
	for pass := start; pass < 13; pass++ {
		// Bare domains and email need a dot, and schemes need a colon.
		if pass == 6 && !strings.ContainsAny(s, ".:") {
			continue
		}
		var candidates map[int]match
		if pass == 7 && !link {
			var err error
			candidates, err = p.matches(s)
			if err != nil {
				panic(err)
			}
			if len(candidates) == 0 {
				continue
			}
		}
		var b strings.Builder
		from := 0
		for i := 0; i < len(s); {
			if s[i] == 2 {
				i += strings.IndexByte(s[i:], 3) + 1
				continue
			}
			var tmp node
			size := p.pattern(&tmp, s, i, d, link, pass, candidates[i])
			if size == 0 {
				_, w := utf8.DecodeRuneInString(s[i:])
				i += w
				continue
			}
			b.WriteString(s[from:i])
			b.WriteString(p.save(tmp.children[0]))
			n.media = n.media || tmp.media
			i += size
			from = i
		}
		if from > 0 {
			b.WriteString(s[from:])
			s = b.String()
			if pass == 1 || pass >= 9 && pass <= 11 {
				pass-- // the result can stand between two others
			}
		}
	}
	p.finish(n, s, link)
}

// finish puts the finished pieces back in their places. In a link, line ends stay as they are.
func (p *parser) finish(n *node, s string, link bool) {
	for len(s) > 0 {
		i := strings.IndexAny(s, "\x02\n")
		if i < 0 || link && s[i] == '\n' && !strings.Contains(s, "\x02") {
			p.text(n, s)
			return
		}
		p.text(n, s[:i])
		s = s[i:]
		if s[0] == '\n' {
			if !link {
				p.add(n, "br")
			}
			p.text(n, "\n")
			s = s[1:]
			continue
		}
		j := strings.IndexByte(s, 3)
		id, _ := strconv.Atoi(s[1:j])
		child := p.stash[id]
		if link && child.tag == "a" {
			p.text(n, child.children[0].value)
		} else {
			n.children = append(n.children, child)
		}
		s = s[j+1:]
	}
}

func (p *parser) pattern(n *node, all string, pos, d int, link bool, pass int, candidate match) int {
	s := all[pos:]
	prev := byte(' ')
	if pos > 0 {
		prev = all[pos-1]
	}
	switch pass {
	case 0:
		// Together with code, so that nothing in a formula is read as something else.
		if s[0] == '$' && !word(prev) && prev != '$' {
			if v := formula.FindString(s); v != "" && (len(v) == len(s) || !word(s[len(v)]) && s[len(v)] != '$') {
				if p.requests != nil {
					p.text(n, v)
				} else {
					p.formula(n, v[2:len(v)-2], false)
				}
				return len(v)
			}
		}
		if s[0] != '`' || prev == '`' || prev == '\\' {
			return 0
		}
		ticks := 1
		for ticks < len(s) && s[ticks] == '`' {
			ticks++
		}
		// If nothing closes all of them, the first ones belong to the code.
		for w := ticks; w > 0; w-- {
			p.work += len(s) / 16
			p.check(d)
			if end := closing(s[ticks:], w); end > 0 {
				p.text(p.add(n, "code"), s[w:ticks+end-w])
				return ticks + end
			}
		}
	case 1, 9, 10, 11:
		if s[0] != '*' && s[0] != '~' {
			return 0
		}
		re, tag := triple, "strong"
		switch pass {
		case 9:
			re = strong
		case 10:
			re, tag = emphasis, "em"
		case 11:
			re, tag = strike, "del"
			if prev == '~' {
				return 0
			}
		}
		m := re.FindStringSubmatch(s)
		if m == nil {
			return 0
		}
		if (pass == 1 || pass == 10) && strings.TrimSpace(m[1]) != m[1] || pass == 11 && strings.HasPrefix(s[len(m[0]):], "~") {
			return 0
		}
		a := p.add(n, tag)
		if pass == 1 {
			a = p.add(a, "em")
		}
		p.patterns(a, m[1], d+1, link, pass+1)
		return len(m[0])
	case 2:
		if s[0] != '@' && s[0] != '#' {
			return 0
		}
		if !strings.ContainsRune(" \n\t'\"({/<", rune(prev)) && !(prev == '[' && s[0] == '@') {
			return 0
		}
		if m := mention.FindStringSubmatch(s); m != nil {
			p.mention(n, m, link)
			if len(n.children) > 0 {
				return len(m[0])
			}
		}
	case 4:
		if strings.HasPrefix(s, "<time:") {
			if i := strings.IndexByte(s, '>'); i > 0 {
				raw := s[6:i]
				for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
					if t, e := time.Parse(layout, strings.Replace(raw, " ", "T", 1)); e == nil && t.Year() > 0 && t.UTC().Year() > 0 && t.UTC().Year() < 10000 {
						p.text(p.add(n, "time", "datetime", utcString(t)), raw)
						return i + 1
					}
				}
				p.text(n, s[:i+1])
				return i + 1
			}
		}
	case 5:
		if s[0] == '!' && strings.HasPrefix(s, "![") {
			return p.picture(n, s)
		}
		if !link && s[0] == '[' && prev != '!' {
			return p.link(n, s, pass, candidate)
		}
	case 6:
		if !link && (prev >= 128 || strings.ContainsRune(" \n\t'\"(,:<", rune(prev))) {
			return p.link(n, s, pass, candidate)
		}
	case 7:
		if !link && candidate.size > 0 {
			return p.link(n, s, pass, candidate)
		}
	case 8:
		if s[0] == '&' {
			if v := entity.FindString(s); v != "" {
				a := p.add(n, "")
				a.value = v
				a.entity = true
				return len(v)
			}
		}
	case 12:
		return p.emoji(n, s, prev)
	}
	return 0
}
func utcString(t time.Time) string {
	t = t.UTC().Truncate(time.Microsecond)
	if t.Nanosecond() != 0 {
		return t.Format("2006-01-02T15:04:05.000000Z")
	}
	return t.Format(time.RFC3339)
}

// EmojiCode looks up a Unicode emoji, including aliases.
func EmojiCode(name string) string { return names[name] }

// KnownEmojiCode says whether a Unicode sequence has a name.
func KnownEmojiCode(code string) bool { return canonical[code] != "" }

// EmojiNames are the names of every Unicode emoji by its code, the usual one first.
func EmojiNames() map[string][]string {
	all := make(map[string][]string, len(canonical))
	for code, name := range canonical {
		all[code] = []string{name}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if code := names[name]; canonical[code] != name {
			all[code] = append(all[code], name)
		}
	}
	return all
}
