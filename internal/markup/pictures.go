// Adapted from Zulip: zerver/lib/markdown/__init__.py and zerver/lib/thumbnail.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: only uploaded pictures, whose previews exist already.

package markup

import (
	"fmt"
	"slices"
	"strings"
)

// Uploads is where the addresses of uploaded files begin.
const Uploads = "/user_uploads/"

// PreviewName is the last part of a preview's address.
const PreviewName = "840x560.jpg"

// mostPictures is how many different pictures a message can link to and still show them.
const mostPictures = 24

// Picture is an uploaded one that has a preview.
type Picture struct {
	Width, Height int
	Type          string
}

// uploaded is a picture in a message: below the text that links to it, or in its place.
type uploaded struct {
	Picture
	address, title, alt string
	inText              bool
}

func (s *uploaded) write(b *strings.Builder) {
	path, ok := strings.CutPrefix(s.address, Uploads)
	if !ok || !safe(s.address) || !has("image/png image/jpeg image/gif image/webp", s.Type) || s.Width <= 0 || s.Height <= 0 {
		panic(ErrInvalid)
	}
	quote := func(v string) string {
		return strings.ReplaceAll(escape.Replace(v), `"`, "&quot;")
	}
	size := fmt.Sprintf(` data-original-content-type="%s" data-original-dimensions="%dx%d"`, s.Type, s.Width, s.Height)
	src := ` src="` + quote(Uploads+"thumbnail/"+path+"/"+PreviewName) + `">`
	if s.inText {
		b.WriteString(`<img alt="` + quote(s.alt) + `" class="inline-image"` + size + ` data-original-src="` + quote(s.address) + `"` + src)
		return
	}
	b.WriteString(`<div class="message_inline_image"><a href="` + quote(s.address) + `"`)
	if s.title != "" {
		b.WriteString(` title="` + quote(s.title) + `"`)
	}
	b.WriteString(`><img` + size + src + `</a></div>`)
}

// upload is the picture at an address. While requests are collected it asks for it.
func (p *parser) upload(address string) (Picture, bool) {
	path, ok := strings.CutPrefix(address, Uploads)
	if !ok {
		return Picture{}, false
	}
	if p.requests != nil {
		p.requests.Files = append(p.requests.Files, path)
	}
	found, ok := p.Pictures[path]
	return found, ok
}

// picture reads ![text](address) at the start of a text.
func (p *parser) picture(n *node, s string) int {
	label, address, _, size := p.explicit(s[1:])
	if size == 0 || !safe(address) {
		return 0
	}
	found, ok := p.upload(address)
	if !ok {
		return 0
	}
	p.add(n, "picture").shown = &uploaded{Picture: found, address: address, alt: words(label, len(label)), inText: true}
	return size + 1
}

// words is a text on one line, with at most this many bytes or so.
func words(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, s)), " ")
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "")
	}
	return s
}

type linked struct{ link, parent, above *node }

// showPictures puts each picture that a message links to below the paragraph with the link.
// What is quoted was shown before.
func (p *parser) showPictures(root *node) {
	if len(p.Pictures) == 0 {
		return
	}
	var all []linked
	different := map[string]bool{}
	var walk func(n, parent, above *node)
	walk = func(n, parent, above *node) {
		if n.tag == "blockquote" {
			return
		}
		if n.tag == "a" && len(n.attrs) > 1 {
			if address := n.attrs[1]; !different[address] {
				if _, ok := p.upload(address); ok {
					different[address] = true
					all = append(all, linked{n, parent, above})
				}
			}
			return
		}
		for _, c := range n.children {
			walk(c, n, parent)
		}
	}
	walk(root, nil, nil)
	if len(different) > mostPictures {
		return
	}
	// How many pictures already stand below a paragraph.
	below := map[*node]int{}
	for _, one := range all {
		address := one.link.attrs[1]
		found, _ := p.upload(address)
		title := words(plainText(one.link), 500)
		bare := title == address
		if bare {
			title = ""
		}
		p.count++
		p.check(0)
		picture := &node{line: one.link.line, tag: "picture", shown: &uploaded{Picture: found, address: address, title: title}}
		alone := bare && len(one.parent.children) == 1
		switch {
		case one.parent.tag == "p" && one.above != nil:
			at := slices.Index(one.above.children, one.parent) + 1
			broken := at < len(one.above.children) && one.above.children[at].value == "\n"
			switch {
			case alone && broken:
				one.above.children = slices.Replace(one.above.children, at-1, at+1, picture)
			case alone:
				one.above.children[at-1] = picture
			case broken:
				below[one.parent]++
				one.above.children = slices.Insert(one.above.children, at+below[one.parent], picture)
			default:
				one.above.children = append(one.above.children, &node{line: one.link.line, value: "\n"}, picture)
				below[one.parent]++
			}
		case one.parent.tag == "li":
			if alone {
				one.parent.children = nil
			}
			one.parent.children = append(one.parent.children, picture)
		default:
			if last := len(root.children) - 1; root.children[last].value != "\n" && root.children[last].tag != "picture" {
				root.children = append(root.children, &node{line: one.link.line, value: "\n"})
			}
			root.children = append(root.children, picture)
		}
	}
}

func plainText(n *node) string {
	if n.tag == "" {
		return n.value
	}
	var b strings.Builder
	for _, c := range n.children {
		b.WriteString(plainText(c))
	}
	return b.String()
}
