package server

import (
	"fmt"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestLinkifiers(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	c := s.newChannel(a, "Tea")
	s.putIn(c, s.ada, s.mei)
	const path = "/realm/filters"
	const list = "/realm/linkifiers"
	v := form("pattern", `T-(?P<n>\d+)`, "url_template", "https://example.com/{n}", "example_input", " T-12 ", "reverse_template", "T-{n}", "alternative_url_templates", `["https://example.org/{n}"]`)
	b.refused("Must be an organization administrator", "POST", path, v)
	q := b.zulip(200, "POST", "/register", form("event_types", `["realm_linkifiers","realm_filters"]`))
	id := number(a.zulip(200, "POST", path, v).at("id"))
	e := b.zulip(200, "GET", fmt.Sprintf("/events?queue_id=%v&last_event_id=%.0f", q.at("queue_id"), q.at("last_event_id")), "")
	equal(t, "change", e.at("events", 0, "realm_linkifiers", 0, "example_input"), "T-12")
	second := number(a.zulip(200, "POST", path, form("pattern", "T-12", "url_template", "https://example.org")).at("id"))
	a.zulip(400, "PATCH", list, form("ordered_linkifier_ids", "["+id+","+id+"]"))
	a.zulip(400, "PATCH", list, form("ordered_linkifier_ids", "["+id+"]"))
	a.zulip(200, "PATCH", list, form("ordered_linkifier_ids", "["+second+","+id+"]"))
	old := b.zulip(200, "POST", "/register", form("event_types", `["realm_linkifiers"]`))
	equal(t, "a program that doesn't know templates", len(old.at("realm_linkifiers").([]any)), 0)
	state := b.zulip(200, "POST", "/register", form("event_types", `["realm_linkifiers","realm_filters"]`, "client_capabilities", `{"notification_settings_null":true,"linkifier_url_template":true}`))
	equal(t, "old", fmt.Sprint(state.at("realm_filters")), "[]")
	equal(t, "new", state.at("realm_linkifiers", 0, "pattern"), "T-12")
	html := b.zulip(200, "POST", "/messages/render", form("content", "T-12")).at("rendered")
	equal(t, "preview", html, `<p><a href="https://example.org">T-12</a></p>`)
	m := a.say(c, "T-12 example.com", "T-12")
	a.zulip(200, "DELETE", path+"/"+second, "")
	a.zulip(200, "PATCH", path+"/"+id, form("pattern", `T-(?P<n>\d+)`, "url_template", "https://example.com/new/{n}"))
	equal(t, "kept", b.zulip(200, "GET", list, "").at("linkifiers", 0, "reverse_template"), "T-{n}")
	msg := b.zulip(200, "GET", "/messages/"+m, "")
	equal(t, "saved", msg.at("message", "content"), html)
	equal(t, "current", msg.at("message", "topic_links", 0, "url"), "https://example.com/new/12")
	equal(t, "bare", msg.at("message", "topic_links", 1, "url"), "https://example.com")
	a.say(c, "T-12 example.com", "Same topic")
	a.tell(s.mei, "T-12")
	page := b.zulip(200, "GET", "/messages?anchor=newest&num_before=3&num_after=0&apply_markdown=false", "")
	for _, i := range []int{0, 1} {
		equal(t, "raw page", page.at("messages", i, "topic_links", 0, "url"), "https://example.com/new/12")
	}
	equal(t, "direct", fmt.Sprint(page.at("messages", 2, "topic_links")), "[]")
	a.zulip(200, "PATCH", path+"/"+id, form("pattern", `T-(?P<n>\d+)`, "url_template", "/item/{n}", "example_input", "", "reverse_template", "", "alternative_url_templates", "[]"))
	cleared := b.zulip(200, "GET", list, "")
	equal(t, "cleared", cleared.at("linkifiers", 0, "example_input"), nil)
	equal(t, "alternatives", fmt.Sprint(cleared.at("linkifiers", 0, "alternative_url_templates")), "[]")

}

func TestLinkifierReorders(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	other := s.signIn("ines@example.com")
	const path = "/realm/linkifiers"
	var ids []string
	for _, p := range []string{"one", "two", "three"} {
		ids = append(ids, number(a.zulip(200, "POST", "/realm/filters", form("pattern", p, "url_template", "/x")).at("id")))
	}
	order := func(c *client, x, y, z int) {
		c.zulip(200, "PATCH", path, form("ordered_linkifier_ids", fmt.Sprintf("[%s,%s,%s]", ids[x], ids[y], ids[z])))
	}
	var wg sync.WaitGroup
	wg.Go(func() { order(a, 1, 2, 0) })
	wg.Go(func() { order(other, 2, 0, 1) })
	wg.Wait()
	list := b.zulip(200, "GET", path, "")
	got := ""
	for i := range ids {
		got += list.at("linkifiers", i, "pattern").(string)
	}
	if got != "twothreeone" && got != "threeonetwo" {
		t.Fatal(got)
	}
	b.zulip(400, "DELETE", "/realm/filters/"+ids[0], "")
	a.zulip(400, "POST", "/realm/filters", form("pattern", "one", "url_template", "/same"))
	a.zulip(400, "POST", "/realm/filters", form("pattern", `\b`, "url_template", "/bad"))
	equal(t, "only committed changes", s.count("SELECT count(*) FROM events WHERE kind='realm_linkifiers'"), 5)
}
