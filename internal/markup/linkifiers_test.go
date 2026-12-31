package markup

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestLinkifierValidation(t *testing.T) {
	const pattern = `#(?P<id>\d+)`
	const template = "https://example.com/{id}"
	for _, bad := range []Linkifier{
		{"", template}, {`\b`, "/x"}, {`a?|b`, "/x"}, {`(?=a)`, "/x"}, {`\C`, "/x"},
		{`(abcdefghij){500}`, "/x"}, {`(?P<id>a)(?P<id>b)`, template},
		{pattern, "/x"}, {pattern, "/{name}"}, {pattern, "/{id"}, {pattern, "/{//id}"},
		{pattern, "javascript:{id}"}, {pattern, "//example.com/{id}"}, {pattern, "/&#47;example.com/{id}"},
	} {
		if err := bad.Validate("", "", nil); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	l := Linkifier{pattern, template}
	if err := l.Validate("#12", "#{id}", []string{"/issues{/id}"}); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"", "#{id}"}, {"wrong", ""}, {"#12", "#{x}"}, {"#12", "{id}"}, {"#12", "#{id"}} {
		if err := l.Validate(pair[0], pair[1], nil); err == nil {
			t.Error(pair)
		}
	}
	for _, alts := range [][]string{{template}, {"/{x}"}, {"/{id}", "/{id}"}, {"file:{id}"}} {
		if err := l.Validate("", "", alts); err == nil {
			t.Error(alts)
		}
	}
}

func TestLinkifierMatches(t *testing.T) {
	list := []Linkifier{{`T-(?P<id>\d+)`, "https://example.com/{id}"}, {`T-1`, "/other"}, {`example\.org`, "/local"}, {`x(?P<path>[^ ]+)`, "/{+path}"}}
	rules, err := CompileRules(list)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rules.TopicLinks(t.Context(), "a.com T-1 T-2 (T-3) AT-4 T-5é example.org x/evil")
	want := []TopicLink{{"a.com", "https://a.com"}, {"T-1", "https://example.com/1"}, {"T-2", "https://example.com/2"}, {"T-3", "https://example.com/3"}, {"example.org", "/local"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	r, err := Render(t.Context(), "T-1 T-2 AT-3 T-4é `T-5` [T-6](/ok) x/evil", Options{Linkifiers: list})
	if err != nil || r.HTML != `<p><a href="https://example.com/1">T-1</a> <a href="https://example.com/2">T-2</a> AT-3 T-4é <code>T-5</code> <a href="/ok">T-6</a> x/evil</p>` {
		t.Fatal(r.HTML, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := rules.TopicLinks(ctx, "T-1"); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestLinkifierExpansion(t *testing.T) {
	for _, test := range []struct{ template, want string }{
		{"/foo/{id}", "/foo/a%2Fb%20c"},
		{"/foo/{+id}", "/foo/a/b%20c"},
		{"/foo{?id*}", "/foo?id=a%2Fb%20c"},
		{"/foo{/id:2}", "/foo/a%2F"},
		{"/foo{#id}", "/foo#a/b%20c"},
		{"{#id}", "#a/b%20c"},
	} {
		list, err := CompileRules([]Linkifier{{`!(?P<id>.+)`, test.template}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := list.TopicLinks(t.Context(), "!a/b c")
		if err != nil || len(got) != 1 || got[0].URL != test.want {
			t.Error(test, got, err)
		}
	}
	r, err := Render(t.Context(), "!"+strings.Repeat("a", 2048), Options{Linkifiers: []Linkifier{{`!(?P<id>.+)`, "/{id}"}}})
	if err != nil || strings.Contains(r.HTML, "href") {
		t.Fatal(err)
	}
}
