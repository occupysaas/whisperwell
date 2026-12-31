// Adapted from Zulip: zerver/lib/email_mirror.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A line in our emails says where the answer
// ends, instead of a library that guesses it.

package notifications

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"

	"golang.org/x/net/html/charset"
)

// mostParts and deepest keep a strange email from costing much.
const (
	mostParts   = 100
	deepest     = 10
	longestPart = 2 << 20 // bytes of one part
)

// answer is what an email says, without what it answers to.
type answer struct {
	text  string
	files bool // there are some, which we leave out
}

type parts struct {
	plain, html string
	files       bool
	seen        int
}

// readAnswer finds the text of an email. marks are the lines that may stand above our
// own text.
func readAnswer(m *mail.Message, marks []string) (answer, error) {
	var p parts
	if err := p.read(textproto.MIMEHeader(m.Header), m.Body, 0); err != nil {
		return answer{}, err
	}
	text := p.plain
	if strings.TrimSpace(text) == "" {
		text = textOnly(p.html)
	}
	return answer{text: withoutQuotes(text, marks), files: p.files}, nil
}

func (p *parts) read(header textproto.MIMEHeader, body io.Reader, depth int) error {
	p.seen++
	if p.seen > mostParts || depth > deepest {
		return errors.New("the email has too many parts")
	}
	kind, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		kind, params = "text/plain", nil
	}
	place, more, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	if place == "attachment" || more["filename"] != "" {
		p.files = true
		return nil
	}
	if strings.HasPrefix(kind, "multipart/") {
		inside := multipart.NewReader(body, params["boundary"])
		for {
			part, err := inside.NextRawPart()
			if err == io.EOF {
				return nil
			}
			if err != nil && p.plain+p.html != "" {
				p.files = true // it's cut off in a large file, after the text
				return nil
			}
			if err != nil {
				return err
			}
			if err := p.read(part.Header, part, depth+1); err != nil {
				return err
			}
		}
	}
	if kind != "text/plain" && kind != "text/html" {
		p.files = true
		return nil
	}
	if kind == "text/plain" && p.plain != "" || kind == "text/html" && p.html != "" {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(header.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	}
	if name := params["charset"]; name != "" && !strings.EqualFold(name, "utf-8") {
		if known, err := charset.NewReaderLabel(name, body); err == nil {
			body = known
		}
	}
	data, err := io.ReadAll(io.LimitReader(body, longestPart+1))
	if err != nil {
		return err
	}
	if len(data) > longestPart {
		return errors.New("the email is too long")
	}
	text := strings.ReplaceAll(strings.ToValidUTF8(strings.ReplaceAll(string(data), "\r\n", "\n"), "�"), "\x00", "")
	if kind == "text/plain" {
		p.plain = text
	} else {
		p.html = text
	}
	return nil
}

var (
	// headerLine is one of those that some programs put above what they quote.
	headerLine = regexp.MustCompile(`^[*_]*\p{L}[^:：]{0,30}[:：][*_]*\s*\S`)
	ruler      = regexp.MustCompile(`^\s*(?:_{10,}|-{3,}.{0,60}-{3,})\s*$`)
	number     = regexp.MustCompile(`\d+`)
	signature  = regexp.MustCompile(`(?m)^--[ \t]*$`)
)

// withoutQuotes cuts an answer where our email begins, and takes away what a program
// writes above it and a signature below the answer.
func withoutQuotes(text string, marks []string) string {
	lines := strings.Split(text, "\n")
	cut := false // whether there was something of ours
	for i, line := range lines {
		// A program can have wrapped the line, so its beginning is enough.
		for _, mark := range marks {
			if strings.Contains(line, mark) {
				lines, cut = lines[:i], true
				break
			}
		}
		if len(lines) == i {
			break
		}
	}
	trim := func() {
		for len(lines) > 0 {
			last := strings.TrimSpace(lines[len(lines)-1])
			if last != "" && !strings.HasPrefix(last, ">") && !ruler.MatchString(last) {
				return
			}
			cut = cut || last != ""
			lines = lines[:len(lines)-1]
		}
	}
	trim()
	if cut && len(lines) > 0 {
		start := len(lines)
		for start > 0 && strings.TrimSpace(lines[start-1]) != "" && !ruler.MatchString(lines[start-1]) {
			start--
		}
		block := lines[start:]
		headers := 0
		for _, line := range block {
			if headerLine.MatchString(strings.TrimSpace(line)) {
				headers++
			}
		}
		last := strings.TrimSpace(lines[len(lines)-1])
		// "On Friday Ada wrote:" in any language, with an address or a date.
		says := func(lines []string) bool {
			text := strings.Join(lines, " ")
			return len(lines) <= 4 && (strings.Contains(text, "@") || len(number.FindAllString(text, 3)) == 3)
		}
		switch {
		case headers >= 3 && headers == len(block) && strings.Contains(strings.Join(block, " "), "@"): // From, Sent, To and Subject
			lines = lines[:start]
		case !strings.HasSuffix(last, ":") && !strings.HasSuffix(last, "："):
		case start > 0 && says(block):
			lines = lines[:start]
		case says(lines[len(lines)-1:]): // right below the answer
			lines = lines[:len(lines)-1]
		}
		trim()
	}
	text = strings.Join(lines, "\n")
	// Only an obvious one: a line with nothing but two hyphens.
	if at := signature.FindAllStringIndex(text, -1); len(at) == 1 {
		text = text[:at[0][0]]
	}
	return strings.TrimSpace(text)
}
