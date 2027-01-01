// Adapted from Zulip: zerver/lib/markdown/__init__.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Previews are added to a message that is
// written already, and pages without a picture have one too.

package markup

import (
	"html"
	"net/url"
	"slices"
	"strings"
)

const (
	// mostLinks is how many links of a message can have a preview.
	mostLinks = 5
	// longestLink is how long their addresses can be.
	longestLink = 2000
	embedStart  = `<div class="message_embed">`
)

// LinkPictures is where the addresses of the pictures in previews begin. NoLinkPicture
// stands for one that a page doesn't have.
const (
	LinkPictures  = "/external_content/"
	NoLinkPicture = LinkPictures + "none"
)

// Embed is a preview of a page. Picture is an address here.
type Embed struct{ Address, Title, Description, Picture string }

// HTML is what goes to the end of a message.
func (e Embed) HTML() string {
	if e.Picture == "" {
		e.Picture = NoLinkPicture
	}
	address, title := html.EscapeString(e.Address), html.EscapeString(e.Title)
	out := embedStart + `<a style="background-image: url(&quot;` + html.EscapeString(e.Picture) + `&quot;)" href="` + address + `" class="message_embed_image"></a>` +
		`<div class="data-container"><div class="message_embed_title"><a href="` + address + `" title="` + title + `">` + title + `</a></div>`
	if e.Description != "" {
		out += `<div class="message_embed_description">` + html.EscapeString(e.Description) + `</div>`
	}
	return out + `</div></div>`
}

// WithoutEmbeds is the HTML of a message as it was before it got previews. They are at
// its end, and no message can write their beginning itself.
func WithoutEmbeds(page string) string {
	before, _, _ := strings.Cut(page, embedStart)
	return before
}

// outside finds the links that can have a preview. What is quoted had one before, and
// what is hidden must not show beside it.
func outside(root *node) (links []string) {
	var walk func(n *node)
	walk = func(n *node) {
		if len(links) == mostLinks || n.tag == "blockquote" || n.spoiler() {
			return
		}
		if n.tag == "a" && len(n.attrs) > 1 {
			if address := n.attrs[1]; previewable(address) && !slices.Contains(links, address) {
				links = append(links, address)
			}
			return
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return links
}

func previewable(address string) bool {
	u, err := url.Parse(address)
	return err == nil && len(address) <= longestLink && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}
