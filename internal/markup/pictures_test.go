package markup

import (
	"fmt"
	"strings"
	"testing"
)

func TestPictures(t *testing.T) {
	const at = "/user_uploads/1/ab/x/"
	o := Options{Pictures: map[string]Picture{"1/ab/x/cat.png": {128, 64, "image/png"}, "1/ab/x/dog.jpg": {4000, 3000, "image/jpeg"}}}
	show := func(name, title string) string {
		size, kind := "128x64", "png"
		if strings.HasSuffix(name, "jpg") {
			size, kind = "4000x3000", "jpeg"
		}
		if title != "" {
			title = ` title="` + title + `"`
		}
		return `<div class="message_inline_image"><a href="` + at + name + `"` + title + `><img data-original-content-type="image/` + kind + `" data-original-dimensions="` + size + `" src="/user_uploads/thumbnail/1/ab/x/` + name + `/840x560.jpg"></a></div>`
	}
	link := func(name, text string) string { return `<a href="` + at + name + `">` + text + `</a>` }
	for in, want := range map[string]string{
		"See [my cat](" + at + "cat.png) and [dog](" + at + "dog.jpg).\n\nBye": "<p>See " + link("cat.png", "my cat") + " and " + link("dog.jpg", "dog") + ".</p>\n" + show("cat.png", "my cat") + show("dog.jpg", "dog") + "<p>Bye</p>",
		"[](" + at + "cat.png)":                                           show("cat.png", ""),
		"[a](" + at + "cat.png) [b](" + at + "cat.png)":                   "<p>" + link("cat.png", "a") + " " + link("cat.png", "b") + "</p>\n" + show("cat.png", "a"),
		"> [a](" + at + "cat.png)":                                        "<blockquote>\n<p>" + link("cat.png", "a") + "</p>\n</blockquote>",
		"* [a](" + at + "cat.png)\n* b":                                   "<ul>\n<li>" + link("cat.png", "a") + show("cat.png", "a") + "</li>\n<li>b</li>\n</ul>",
		"**[a\"<](" + at + "cat.png)**":                                   "<p><strong>" + link("cat.png", "a\"&lt;") + "</strong></p>\n" + show("cat.png", "a&quot;&lt;"),
		"```spoiler Guess\n# **[a](" + at + "cat.png)**\nEnd\n```\nAfter": `<div class="spoiler-block"><div class="spoiler-header">` + "\n<p>Guess</p>\n" + `</div><div class="spoiler-content" aria-hidden="true">` + "\n<h1><strong>" + link("cat.png", "a") + "</strong></h1>\n" + show("cat.png", "a") + "<p>End</p>\n</div></div>\n<p>After</p>",
		"|a|\n|-|\n|[a](" + at + "cat.png)|":                              "<table>\n<thead>\n<tr>\n<th>a</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>" + link("cat.png", "a") + "</td>\n</tr>\n</tbody>\n</table>\n" + show("cat.png", "a"),
		"* **[a](" + at + "cat.png)**":                                    "<ul>\n<li><strong>" + link("cat.png", "a") + "</strong>" + show("cat.png", "a") + "</li>\n</ul>",
		"[](" + at + "cat.png)\n\nBye":                                    show("cat.png", "") + "<p>Bye</p>",
		"[a](" + at + "other.png)":                                        "<p>" + link("other.png", "a") + "</p>",
		"[a](https://example.com/cat.png)":                                `<p><a href="https://example.com/cat.png">a</a></p>`,
		"`[a](" + at + "cat.png)`":                                        "<p><code>[a](" + at + "cat.png)</code></p>",
		"A ![my \"cat\"](" + at + "cat.png) here":                         `<p>A <img alt="my &quot;cat&quot;" class="inline-image" data-original-content-type="image/png" data-original-dimensions="128x64" data-original-src="` + at + `cat.png" src="/user_uploads/thumbnail/1/ab/x/cat.png/840x560.jpg"> here</p>`,
		"![a](" + at + "other.png)":                                       "<p>![a](" + at + "other.png)</p>",
	} {
		r, err := Render(t.Context(), in, o)
		if err != nil || r.HTML != want {
			t.Errorf("%s (%v)\n is %s\nnot %s", in, err, r.HTML, want)
		}
	}
	// So many are only links.
	many := Options{Pictures: map[string]Picture{}}
	var text strings.Builder
	for i := range 25 {
		name := fmt.Sprintf("1/ab/x/%d.png", i)
		many.Pictures[name] = Picture{1, 1, "image/png"}
		fmt.Fprintf(&text, "[%d](/user_uploads/%s)\n", i, name)
	}
	if r, err := Render(t.Context(), text.String(), many); err != nil || strings.Contains(r.HTML, "<img") {
		t.Error(r.HTML, err)
	}
	q, err := RequestsFor(t.Context(), "[a]("+at+"cat.png) ![b]("+at+"dog.jpg) `[c]("+at+"c.png)` [d](https://example.com"+at+"d.png)")
	if err != nil || strings.Join(q.Files, " ") != "1/ab/x/cat.png 1/ab/x/dog.jpg" {
		t.Error(q.Files, err)
	}
	for _, bad := range []Picture{{0, 1, "image/png"}, {1, 1, "image/svg+xml"}} {
		if r, err := Render(t.Context(), "[a]("+at+"cat.png)", Options{Pictures: map[string]Picture{"1/ab/x/cat.png": bad}}); err != ErrInvalid || r.HTML != "" {
			t.Error(r.HTML, err)
		}
	}
}
