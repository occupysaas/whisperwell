// Adapted from Zulip: zerver/tests/test_markdown.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: ported cases to table tests and added a DOM fuzz oracle.

package markup

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type sample struct {
	Name, Input string
	Expected    string  `json:"expected_output"`
	Text        *string `json:"text_content"`
	Faces       bool    `json:"translate_emoticons"`
}

func samples() []sample {
	var data struct {
		Regular []sample    `json:"regular_tests"`
		Links   [][3]string `json:"linkify_tests"`
	}
	if err := json.Unmarshal([]byte(fixture), &data); err != nil {
		panic(err)
	}
	if len(data.Regular) != 205 || len(data.Links) != 82 {
		panic("fixture count")
	}
	for i, row := range data.Links {
		u := row[2]
		href := u
		if !strings.Contains(u, "://") {
			href = "http://" + u
			if strings.Contains(u, "@") {
				href = "mailto:" + u
			}
		}
		data.Regular = append(data.Regular, sample{Name: fmt.Sprintf("link%d", i), Input: row[0], Expected: strings.Replace(row[1], "%s", `<a href="`+href+`">`+u+"</a>", 1)})
	}
	return data.Regular
}

type difference struct{ html, reason, text string }

var exceptions = map[string]difference{
	"inline_image":                {"<p>Google logo today: <a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a><br>\nKinda boring</p>", "no embedded media or previews", ""},
	"two_inline_images":           {"<p>Google logo today: <a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a><br>\nKinda boring<br>\nZulip logo: <a href=\"https://zulip.com/static/images/logo/zulip-icon-128x128.png\">https://zulip.com/static/images/logo/zulip-icon-128x128.png</a></p>", "no embedded media or previews", ""},
	"deduplicate_inline_previews": {"<p>Google logo today: <a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a><br>\nKinda boringGoogle logo today: <a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a><br>\nKinda boring</p>", "no embedded media or previews", ""},
	"bulleted_list_inlining":      {"<ul>\n<li>Google?</li>\n<li>Google. <a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a></li>\n<li>Google!</li>\n</ul>", "no embedded media or previews", ""},
	"only_inline_image":           {"<p><a href=\"https://www.google.com/images/srpr/logo4w.png\">https://www.google.com/images/srpr/logo4w.png</a></p>", "no embedded media or previews", ""},
	"only_named_inline_image":     {"<p><a href=\"https://www.google.com/images/srpr/logo4w.png\">Google link</a></p>", "no embedded media or previews", ""},
	"only_inline_video":           {"<p><a href=\"https://file-examples-com.github.io/uploads/2017/04/file_example_MP4_480_1_5MG.mp4\">https://file-examples-com.github.io/uploads/2017/04/file_example_MP4_480_1_5MG.mp4</a></p>", "no embedded media or previews", ""},
	"only_named_inline_video":     {"<p><a href=\"https://file-examples-com.github.io/uploads/2017/04/file_example_MP4_480_1_5MG.mp4\">Google link</a></p>", "no embedded media or previews", ""},
	"only_inline_audio_camo":      {"<p>![Audio link](<a href=\"http://example.com/audio.mp3\">http://example.com/audio.mp3</a>)</p>", "no embedded media or previews", ""},
	"zulip_emoji":                 {"<p>:zulip:</p>", "no embedded media or previews", ""},
	"spoiler_with_inline_image":   {"<div class=\"spoiler-block\"><div class=\"spoiler-header\">\n<p>header</p>\n</div><div class=\"spoiler-content\" aria-hidden=\"true\">\n<p>Content <a href=\"http://example.com/image.png\">http://example.com/image.png</a></p>\n</div></div>", "no embedded media or previews", ""},
}

// layout is Zulip's second copy of a formula, for looking at. It needs styles that our
// policy for content refuses, so browsers lay out the first one.
const layout = `<span class="katex-html" aria-hidden="true">`

func withoutLayout(page string) string {
	for {
		start := strings.Index(page, layout)
		if start < 0 {
			return page
		}
		end, open := start+len(layout), 1
		for open > 0 {
			next := strings.IndexByte(page[end:], '<')
			end += next + 1
			switch {
			case strings.HasPrefix(page[end:], "span"):
				open++
			case strings.HasPrefix(page[end:], "/span>"):
				open--
			}
		}
		page = page[:start] + page[end+len("/span>"):]
	}
}

func TestFixture(t *testing.T) {
	used := map[string]bool{}
	for i, x := range samples() {
		o := Options{Organization: "http://zulip.testserver", ByID: map[int]User{7: {ID: 7, Name: "Zoe"}}, Emoticons: x.Faces}
		r, e := Render(t.Context(), x.Input, o)
		if e != nil {
			t.Errorf("error %d %v", i, e)
			continue
		}
		if r.HTML != withoutLayout(x.Expected) {
			diff, ok := exceptions[x.Name]
			used[x.Name] = true
			if !ok || diff.html != r.HTML || diff.reason == "" {
				t.Errorf("html %d %s %q", i, x.Name, r.HTML)
			}
		}
		if x.Text != nil {
			diff := exceptions[x.Name]
			if diff.text != "" && r.Text == *x.Text {
				t.Errorf("remove text exception for %s", x.Name)
			}
			if r.Text == *x.Text || diff.text != "" && diff.text == r.Text {
				continue
			}
			t.Errorf("text %d %q want %q", i, r.Text, *x.Text)
		}
	}
	for k := range exceptions {
		if !used[k] {
			t.Errorf("remove %s", k)
		}
	}
}

func directory() Options {
	ada := User{ID: 1, Name: "Ada"}
	return Options{
		ByName: map[string]User{"Ada": ada, "Former": {ID: 2, Name: "Former", Inactive: true}},
		ByID:   map[int]User{1: ada}, Groups: map[string]int{"Team": 3},
		Channels:   map[string]ChannelInfo{"Tea": {ID: 4}},
		Pictures:   map[string]Picture{"1/a.png": {5, 4, "image/png"}},
		Linkifiers: []Linkifier{{`#(?P<id>[0-9]{2,8})`, "https://trac.example.com/ticket/{id}"}, {`#\d+`, "https://example.com/"}}}
}

func TestMentions(t *testing.T) {
	for _, x := range []struct{ in, html, flags string }{
		{"@**Ada**", `<span class="user-mention" data-user-id="1">@Ada</span>`, "p"},
		{"@**Ada|1**", `<span class="user-mention" data-user-id="1">@Ada</span>`, "p"},
		{"@**|1**", `<span class="user-mention" data-user-id="1">@Ada</span>`, "p"},
		{"@**Wrong|1**", "@<strong>Wrong|1</strong>", ""},
		{"@**Ada|2**", "@<strong>Ada|2</strong>", ""},
		{"@_**Ada**", `<span class="user-mention silent" data-user-id="1">Ada</span>`, ""},
		{"@**Former**", `<span class="user-mention silent" data-user-id="2">Former</span>`, ""},
		{"@*Team*", `<span class="user-group-mention" data-user-group-id="3">@Team</span>`, "g"},
		{"@_*Team*", `<span class="user-group-mention silent" data-user-group-id="3">Team</span>`, ""},
		{"@**topic**", `<span class="topic-mention">@topic</span>`, "t"},
		{"@**channel**", `<span class="user-mention channel-wildcard-mention" data-user-id="*">@channel</span>`, "s"},
		{"#**Tea**", `<a class="stream" data-stream-id="4" href="/#narrow/channel/4-Tea">#Tea</a>`, "c"},
		{"#**Tea>A.B**", `<a class="stream-topic" data-stream-id="4" href="/#narrow/channel/4-Tea/topic/A.2EB">#Tea &gt; A.B</a>`, "c"},
		{"#**Tea>A.B@5**", `<a class="message-link" href="/#narrow/channel/4-Tea/topic/A.2EB/near/5">#Tea &gt; A.B @ 💬</a>`, "c"},
		{"#**Coffee>A.B@6**", "#<strong>Coffee&gt;A.B@6</strong>", ""},
		{"[#**Tea**](https://example.com)", `<a href="https://example.com">#**Tea**</a>`, ""},
		{"#123", `<a href="https://trac.example.com/ticket/123">#123</a>`, ""},
		{"<time:2017-12-31T05:30+05:30>", `<time datetime="2017-12-31T00:00:00Z">2017-12-31T05:30+05:30</time>`, ""},
		{"<time:bad>", "&lt;time:bad&gt;", ""},
	} {
		r, e := Render(t.Context(), x.in, directory())
		if e != nil || !r.Safe || r.HTML != "<p>"+x.html+"</p>" || len(r.People)+len(r.Groups)+len(r.Channels) > len(x.flags) || r.People[1] != (x.flags == "p") || r.Groups[3] != (x.flags == "g") || r.Channels[4] != (x.flags == "c") || r.StreamWildcard != (x.flags == "s") || r.TopicWildcard != (x.flags == "t") {
			t.Errorf("%s: %+v %v", x.in, r, e)
		}
	}
}

func TestBatch(t *testing.T) {
	q, e := RequestsFor(t.Context(), "@**Ada** @**|1** @*Team* #**Tea>A.B@5** `@**Hidden**`")
	if e != nil || !reflect.DeepEqual(q, Requests{[]string{"Ada"}, []string{"Team"}, []int{1}, []ChannelLink{{"Tea", "A.B"}}, nil, nil}) {
		t.Fatal(q, e)
	}
	for _, s := range []string{"all", "stream", "everyone", "channel"} {
		r, e := Render(t.Context(), "@**"+s+"**", directory())
		if e != nil || !r.StreamWildcard {
			t.Fatal(r, e)
		}
	}
	body := "@**Ada** @*Team* @**topic** @**all**"
	for _, s := range []string{"> " + body, Quote(body), "`" + body + "`", "\\@**Ada**"} {
		r, e := Render(t.Context(), s, directory())
		if e != nil || len(r.People)+len(r.Groups) > 0 || r.StreamWildcard || r.TopicWildcard || strings.HasPrefix(r.HTML, "<blockquote>") && strings.Count(r.HTML, " silent") != 4 {
			t.Fatal(r, e)
		}
	}
	r, e := Render(t.Context(), "```spoiler\n"+body+"\n```", directory())
	if e != nil || !r.People[1] || !r.Groups[3] || !r.StreamWildcard || !r.TopicWildcard {
		t.Fatal(r, e)
	}
}

func TestLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	for _, x := range []struct {
		ctx context.Context
		s   string
		err error
	}{
		{ctx, "ok", context.Canceled}, {expired, "ok", context.DeadlineExceeded},
		{t.Context(), strings.Repeat("😄", 10001), ErrLimit},
		{t.Context(), strings.Repeat(">", 100) + "x", ErrLimit},
		{t.Context(), strings.Repeat("😄", 10000), ErrLimit},
		{t.Context(), strings.Repeat("* a\n", 2500), nil},
	} {
		r, e := Render(x.ctx, x.s, Options{})
		if e != x.err || e != nil && (r.HTML != "" || r.Safe) {
			t.Fatalf("length %d: %v", len(x.s), e)
		}
	}
}

func TestAddresses(t *testing.T) {
	for _, s := range []string{"javascript:alert(1)", "JavaScript:alert(1)", "java\tscript:alert(1)", "data:text/html,x", "file:///etc", "x", "//example.org", "/\\example.org", "#a\nb", "https://a/" + strings.Repeat("a", 2048)} {
		if safe(s) {
			t.Error(s)
		}
	}
	for _, tmpl := range []string{"javascript:{id}", "//evil/{id}", "https://example.com/{missing}"} {
		r, _ := Render(t.Context(), "#123", Options{Linkifiers: []Linkifier{{`#(?P<id>\d+)`, tmpl}}})
		if strings.Contains(r.HTML, "href") {
			t.Fatal(r)
		}
	}
}

func FuzzRender(f *testing.F) {
	for _, x := range samples() {
		f.Add(x.Input)
	}
	for _, x := range likeZulip().Cases {
		f.Add(x[0])
	}
	for _, s := range []string{"```js\n</code>", "[x](JaVaScRiPt&#58;alert(1))", `<span class="emoji" onload="x">`, strings.Repeat(">", 40), "@**Ada** #123 #**Tea**", "```python hl_lines=\"1\"\nx=1\n```", `$$\href{x}{\text{</math><b>}}$$`, `$$\color{#f00}\cancel{\boxed{x}}$$`, "* [a](/user_uploads/1/a.png)\n\n![\"b\"](/user_uploads/1/a.png)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, e := Render(t.Context(), s, directory())
		if e != nil {
			if r.Safe || r.HTML != "" || e == ErrInvalid {
				t.Fatal(e)
			}
			return
		}
		if !r.Safe || len(r.HTML) > 524288 {
			t.Fatal("invalid result")
		}
		nodes, e := html.ParseFragment(strings.NewReader(r.HTML), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
		if e != nil {
			t.Fatal(e)
		}
		for _, n := range nodes {
			checkDOM(t, n, "root", false)
		}
	})
}

func checkDOM(t *testing.T, n *html.Node, parent string, link bool) {
	if n.Type == html.TextNode {
		return
	}
	if n.Data == "math" && n.Namespace == "math" && parent == "span" {
		checkMath(t, n)
		return
	}
	if attribute(n, "class") == "message_inline_image" && has("root div li", parent) {
		checkPicture(t, n.FirstChild.FirstChild)
		return
	}
	if attribute(n, "class") == "inline-image" && allowed(parent, "picture") {
		checkPicture(t, n)
		return
	}
	if n.Type != html.ElementNode || n.Namespace != "" || !allowed(parent, n.Data) || link && n.Data == "a" {
		t.Fatalf("unexpected element %q", n.Data)
	}
	for _, a := range n.Attr {
		if a.Namespace != "" || !valid(n.Data, a.Key, a.Val) {
			t.Fatalf("unexpected attribute %+v", a)
		}
		if a.Key == "href" {
			name, _, _ := strings.Cut(strings.ToLower(a.Val), ":")
			if has("javascript data vbscript file blob about view-source", name) || strings.HasPrefix(a.Val, "//") || strings.ContainsAny(a.Val, " \t\r\n") {
				t.Fatal(a.Val)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		checkDOM(t, c, n.Data, link || n.Data == "a")
	}
}

func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// checkPicture looks at an img. All there is besides it is the link around it.
func checkPicture(t *testing.T, n *html.Node) {
	if n.Data != "img" || attribute(n, "src") != "/user_uploads/thumbnail/1/a.png/840x560.jpg" || n.FirstChild != nil {
		t.Fatalf("unexpected picture %+v", n)
	}
	for _, a := range n.Attr {
		if !has("alt class src data-original-src data-original-dimensions data-original-content-type", a.Key) {
			t.Fatalf("unexpected attribute %+v of a picture", a)
		}
	}
	if up := n.Parent; attribute(n, "class") == "" && (up.Data != "a" || attribute(up, "href") != "/user_uploads/1/a.png" || up.NextSibling != nil || n.NextSibling != nil) {
		t.Fatalf("unexpected link around a picture: %+v", up)
	}
}

func checkMath(t *testing.T, n *html.Node) {
	if n.Type == html.TextNode {
		return
	}
	if n.Type != html.ElementNode || n.Namespace != "math" || !mathTags[n.Data] {
		t.Fatalf("unexpected element %q in a formula", n.Data)
	}
	for _, a := range n.Attr {
		if a.Key == "xmlns" && n.Data == "math" && a.Val == mathSpace || a.Key == "encoding" && a.Val == "application/x-tex" || a.Key == "class" && a.Val == numbered {
			continue
		}
		if a.Namespace != "" || !mathAttributes[a.Key] || !mathValue.MatchString(a.Val) {
			t.Fatalf("unexpected attribute %+v in a formula", a)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		checkMath(t, c)
	}
}

func TestBudgets(t *testing.T) {
	for _, x := range []struct {
		input string
		rules []Linkifier
	}{
		{strings.Repeat("😄", 6000), nil},
		{strings.Repeat("x ", 2001), []Linkifier{{"x", "https://example.com"}}},
		{"x", []Linkifier{{strings.Repeat("a", 513), "https://example.com"}}},
		{"x", make([]Linkifier, 33)},
	} {
		r, e := Render(t.Context(), x.input, Options{Linkifiers: x.rules})
		if e != ErrLimit || r.Safe || r.HTML != "" {
			t.Fatal(e)
		}
	}
	// A short row with thousands of empty cells can exhaust the node budget.
	r, e := Render(t.Context(), "a|b\n-|- \n"+strings.Repeat("a|", 4900)+"a", Options{})
	if e != nil || !r.Safe {
		t.Fatal(e)
	}
}

func TestHighlightedLine(t *testing.T) {
	r, e := Render(t.Context(), "```python hl_lines=\"2\"\na\nb\n```", Options{})
	if e != nil || !strings.Contains(r.HTML, `<span class="hll"><span class="n">b</span>`+"\n</span>") {
		t.Fatal(r, e)
	}
}

func TestOwnEmoji(t *testing.T) {
	const party = EmojiPrefix + "ab12.gif"
	const picture = `<img alt=":%s:" class="emoji" src="` + party + `" title="%s">`
	o := Options{Emoji: map[string]string{"party_hat": party, "tada": party}}
	for in, want := range map[string]string{
		"a :party_hat: b":  "<p>a " + fmt.Sprintf(picture, "party_hat", "party hat") + " b</p>",
		":tada:":           "<p>" + fmt.Sprintf(picture, "tada", "tada") + "</p>",
		"`:tada:` :other:": "<p><code>:tada:</code> :other:</p>",
	} {
		r, err := Render(t.Context(), in, o)
		if err != nil || r.HTML != want {
			t.Errorf("%s: %v\n%s\n%s", in, err, r.HTML, want)
		}
	}
	if r, _ := Render(t.Context(), "a :party_hat:", o); r.Text != "a :party_hat:" {
		t.Error(r.Text)
	}
	if _, err := Render(t.Context(), ":tada:", Options{Emoji: map[string]string{"tada": "https://example.com/a.png"}}); err == nil {
		t.Error("a picture from elsewhere")
	}
}
