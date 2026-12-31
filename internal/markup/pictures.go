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

// linked is a link to a picture, below all that it stands in.
type linked struct {
	link *node
	in   []*node
}

// showPictures puts each picture that a message links to below the paragraph, or the like,
// with the link. What is quoted was shown before.
func (p *parser) showPictures(root *node) {
	if len(p.Pictures) == 0 {
		return
	}
	var all []linked
	different := map[string]bool{}
	var walk func(n *node, in []*node)
	walk = func(n *node, in []*node) {
		if n.tag == "blockquote" {
			return
		}
		if n.tag == "a" && len(n.attrs) > 1 {
			if address := n.attrs[1]; !different[address] {
				if _, ok := p.upload(address); ok {
					different[address] = true
					all = append(all, linked{n, slices.Clone(in)})
				}
			}
			return
		}
		for _, c := range n.children {
			walk(c, append(in, n))
		}
	}
	walk(root, nil)
	if len(different) > mostPictures {
		return
	}
	below := map[*node]int{} // how many pictures already stand below something
	for _, one := range all {
		p.show(one, below)
	}
}

func (p *parser) show(one linked, below map[*node]int) {
	address := one.link.attrs[1]
	found, _ := p.upload(address)
	title := words(plainText(one.link), 500)
	bare := title == address
	if bare {
		title = ""
	}
	p.count++
	p.check(0)
	shown := &node{line: one.link.line, tag: "picture", shown: &uploaded{Picture: found, address: address, title: title}}
	// The innermost part that can hold it, so that it stays in a spoiler or a list. The
	// parts around the link that can't are above it.
	last := len(one.in) - 1
	at, above := last, one.link
	for !has("root div li", one.in[at].tag) {
		above = one.in[at]
		at--
	}
	holder := one.in[at]
	alone := bare && len(one.in[last].children) == 1
	if holder.tag == "li" && above.tag != "p" && above.tag != "table" {
		if alone && at == last {
			holder.children = nil
		}
		holder.children = append(holder.children, shown)
		return
	}
	i := slices.Index(holder.children, above) + 1
	broken := i < len(holder.children) && holder.children[i].value == "\n"
	switch {
	case alone && above.tag == "p" && at == last-1:
		if broken {
			holder.children = slices.Delete(holder.children, i, i+1)
		}
		holder.children[i-1] = shown
	case broken:
		below[above]++
		holder.children = slices.Insert(holder.children, i+below[above], shown)
	default:
		below[above]++
		holder.children = slices.Insert(holder.children, i, &node{line: one.link.line, value: "\n"}, shown)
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
