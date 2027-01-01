package server

import (
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/previews"
)

func TestLinkPreviews(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, _ := newPeopleSite(t)
	var asked atomic.Int32
	during := func() {} // what happens while a page is open
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pot.png" {
			_ = png.Encode(w, image.NewGray(image.Rect(0, 0, 400, 400)))
			return
		}
		asked.Add(1)
		during()
		w.Header().Set("Content-Type", "text/html")
		picture := ""
		if r.URL.Path == "/pot" {
			picture = `<meta property="og:image" content="/pot.png">`
		}
		_, _ = fmt.Fprintf(w, `<title>About "%s"</title><meta name="description" content="<b>Words</b> zebra">%s`, r.URL.Path, picture)
	}))
	t.Cleanup(web.Close)
	sites, err := outbound.ReadSites(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	opener := &previews.Service{DB: s.db, Auth: &auth.Service{DB: s.db}, Site: s.url, Sites: sites}
	work := func() {
		t.Helper()
		if err := opener.Work(t.Context()); err != nil {
			t.Fatal(err)
		}
		equal(t, "left", s.count("SELECT count(*) FROM link_jobs"), 0)
	}
	tea := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(tea, s.ada, s.mei)
	shown := func(id any) string {
		t.Helper()
		return mei.zulip(200, "GET", fmt.Sprintf("/messages/%v", id), "").at("message", "content").(string)
	}
	embeds := func(id any) int { t.Helper(); return strings.Count(shown(id), `<div class="message_embed">`) }
	send := func(c *client, text string) any {
		t.Helper()
		return c.zulip(200, "POST", "/messages", form("type", "stream", "to", tea, "topic", "Plan", "content", text)).at("id")
	}

	// Nobody opens anything until an administrator turns it on.
	early := send(mei, web.URL+"/early")
	work()
	mei.zulip(400, "PATCH", "/realm", form("inline_url_embed_preview", "true"))
	ada.zulip(200, "PATCH", "/realm", form("inline_url_embed_preview", "true"))
	work()
	equal(t, "before", embeds(early), 0)
	equal(t, "asked before", asked.Load(), int32(0))

	// The message gets the preview, and everyone who may read it hears of it.
	queue := mei.zulip(200, "POST", "/register", form("event_types", `["update_message"]`))
	id := send(mei, "See "+web.URL+"/pot#part")
	before := shown(id)
	work()
	after := shown(id)
	if !strings.HasPrefix(after, before+`<div class="message_embed"><a style="background-image: url(&quot;/external_content/`) || !strings.Contains(after, `>About &#34;/pot&#34;</a></div><div class="message_embed_description">&lt;b&gt;Words&lt;/b&gt; zebra</div></div></div>`) ||
		!strings.Contains(after, `href="`+web.URL+`/pot#part" class="message_embed_image"`) {
		t.Errorf("the message is %s", after)
	}
	heard := mei.zulip(200, "GET", fmt.Sprintf("/events?queue_id=%v&last_event_id=-1", queue.at("queue_id")), "").at("events").([]any)
	equal(t, "events", len(heard), 1)
	event := heard[0].(map[string]any)
	equal(t, "event", fmt.Sprint(event["rendering_only"], event["user_id"], event["message_id"], event["rendered_content"] == after), fmt.Sprint(true, nil, id, true))
	equal(t, "edits", s.count("SELECT count(*) FROM messages WHERE last_edit_timestamp IS NOT NULL"), 0)

	_, robot := ada.newBot("robot")
	_, key, _ := (&http.Request{Header: robot.header}).BasicAuth()
	// Its picture comes from us, and only to people who are signed in.
	_, rest, _ := strings.Cut(after, "url(&quot;")
	picture, _, _ := strings.Cut(rest, "&quot;")
	for path, status := range map[string]int{picture: 200, "/external_content/none": 200, "/external_content/other": 404, "/external_content/%00": 404} {
		if got, _ := noam.http.Get(s.url + path); got.StatusCode != status {
			t.Errorf("%s: %d", path, got.StatusCode)
		} else if status == 200 && got.Header.Get("Content-Type") != "image/png" {
			t.Errorf("%s is %s", path, got.Header.Get("Content-Type"))
		}
		asked, _ := http.NewRequest("GET", s.url+path, nil)
		asked.SetBasicAuth("robot-bot@whisperwell.invalid", key)
		if got, _ := http.DefaultClient.Do(asked); got.StatusCode != status {
			t.Errorf("%s for a program: %d", path, got.StatusCode)
		}
		asked.SetBasicAuth("robot-bot@whisperwell.invalid", key[:len(key)-4]+"AAAA")
		if got, _ := http.DefaultClient.Do(asked); got.StatusCode != 404 {
			t.Errorf("%s with a wrong key: %d", path, got.StatusCode)
		}
		if got, _ := http.Get(s.url + path); got.StatusCode != 404 {
			t.Errorf("%s for a stranger: %d", path, got.StatusCode)
		}
	}

	// The same page isn't opened again at once. Words of the preview aren't found.
	now := asked.Load()
	again := send(mei, web.URL+"/pot")
	work()
	equal(t, "again", embeds(again), 1)
	equal(t, "asked again", asked.Load(), now)
	mei.zulip(200, "PATCH", fmt.Sprintf("/messages/%v", again), form("topic", "Pots")) // it's indexed again
	equal(t, "still", embeds(again), 1)
	equal(t, "found", len(mei.zulip(200, "GET", "/messages?anchor=newest&num_before=9&num_after=0&narrow="+`%5B%7B%22operator%22%3A%22search%22%2C%22operand%22%3A%22zebra%22%7D%5D`, "").at("messages").([]any)), 0)

	// An edit brings others, also while the first page is being opened.
	waits := send(mei, web.URL+"/first")
	changed := false
	during = func() {
		if !changed {
			changed = true
			mei.zulip(200, "PATCH", fmt.Sprintf("/messages/%v", waits), form("content", web.URL+"/second"))
		}
	}
	work()
	during = func() {}
	if html := shown(waits); embeds(waits) != 1 || !strings.Contains(html, "/second&#34;") || strings.Contains(html, "first") {
		t.Errorf("after an edit: %s", html)
	}
	mei.zulip(200, "PATCH", fmt.Sprintf("/messages/%v", waits), form("content", "nothing"))
	work()
	equal(t, "without a link", shown(waits), "<p>nothing</p>")

	// Deleted meanwhile.
	gone := send(ada, web.URL+"/gone")
	during = func() { ada.zulip(200, "DELETE", fmt.Sprintf("/messages/%v", gone), "") }
	work()
	during = func() {}

	// Quotes, spoilers, our own pages and files have none, and only the first five links.
	now = asked.Load()
	none := send(mei, "> "+web.URL+"/a\n\n```spoiler Hidden\n"+web.URL+"/b\n```\n\n"+s.url+"/c `"+web.URL+"/d` ftp://example.com/e http://me:pw@example.com/f")
	work()
	equal(t, "none", embeds(none), 0)
	equal(t, "asked for none", asked.Load(), now)
	many := ""
	for i := range 7 {
		many += fmt.Sprintf("%s/many%d %s/many%d\n", web.URL, i, web.URL, i)
	}
	several := send(mei, many)
	work()
	equal(t, "several", embeds(several), 5)

	// Messages of bots have none, and what still waits has none after it was turned off.
	robot.zulip(200, "POST", "/messages", form("type", "private", "to", "["+s.ada+"]", "content", web.URL+"/robot"))
	equal(t, "of a bot", s.count("SELECT count(*) FROM link_jobs"), 0)
	send(mei, web.URL+"/late")
	equal(t, "waiting", s.count("SELECT count(*) FROM link_jobs"), 1)
	ada.zulip(200, "PATCH", "/realm", form("inline_url_embed_preview", "false"))
	now = asked.Load()
	work()
	equal(t, "asked after", asked.Load(), now)

	// Pages go when no message has them any more.
	s.exec("UPDATE link_pages SET fetched_at = now() - interval '2 days'")
	kept := s.count("SELECT count(DISTINCT page_id) FROM message_link_pages")
	if err := opener.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "kept", s.count("SELECT count(*) FROM link_pages"), kept)
}

// A server that stopped while it opened a page leaves the message for the next one. Nobody
// opens a page that someone else is opening.
func TestLinkPreviewsOfServers(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	ada.zulip(200, "PATCH", "/realm", form("inline_url_embed_preview", "true"))
	var asked atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<title>Tea</title><meta name="description" content="x">`))
	}))
	t.Cleanup(web.Close)
	sites, err := outbound.ReadSites(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	opener := func() *previews.Service {
		return &previews.Service{DB: s.db, Auth: &auth.Service{DB: s.db}, Site: s.url, Sites: sites}
	}
	send := func(path string) string {
		t.Helper()
		return fmt.Sprint(mei.zulip(200, "POST", "/messages", form("type", "private", "to", "["+s.ada+"]", "content", web.URL+path+"#a "+web.URL+path+"#b")).at("id"))
	}
	embeds := func(id string) int {
		return strings.Count(s.one("SELECT rendered_content FROM messages WHERE message_id = $1", id), `class="message_embed"`)
	}
	work := func() {
		t.Helper()
		if err := opener().Work(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	one, two := send("/same"), send("/same")
	var all sync.WaitGroup
	for range 2 {
		all.Go(func() {
			if err := opener().Work(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	equal(t, "asked", asked.Load(), int32(1))
	equal(t, "previews", embeds(one)+embeds(two), 4)

	for i, tt := range []struct {
		tries int
		taken string
		left  int
		shown int
	}{{1, "now()", 1, 0}, {4, "now() - interval '3 minutes'", 0, 2}, {5, "now() - interval '3 minutes'", 0, 0}} {
		id := send(fmt.Sprintf("/stop%d", i))
		s.exec("UPDATE link_jobs SET tries = $1, taken_at = "+tt.taken, tt.tries)
		work()
		equal(t, fmt.Sprintf("left after %d tries", tt.tries), s.count("SELECT count(*) FROM link_jobs"), tt.left)
		equal(t, fmt.Sprintf("shown after %d tries", tt.tries), embeds(id), tt.shown)
		s.exec("DELETE FROM link_jobs")
	}

	// A page whose opener stopped is opened by another one.
	address := web.URL + "/begun"
	s.exec("INSERT INTO link_pages (address, fetched_at) VALUES ($1, now() - interval '31 seconds')", address)
	id := send("/begun")
	work()
	equal(t, "begun", embeds(id), 2)
}

// What can't be saved leaves the other previews alone.
func TestLinkPreviewsWithAnError(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	ada.zulip(200, "PATCH", "/realm", form("inline_url_embed_preview", "true"))
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, `<title>%s</title><meta name="description" content="x">`, r.URL.Path)
	}))
	t.Cleanup(web.Close)
	sites, err := outbound.ReadSites(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.exec("ALTER TABLE link_pages ADD CHECK (title <> '/bad')")
	id := fmt.Sprint(mei.zulip(200, "POST", "/messages", form("type", "private", "to", "["+s.ada+"]", "content", web.URL+"/bad "+web.URL+"/good")).at("id"))
	if err := (&previews.Service{DB: s.db, Auth: &auth.Service{DB: s.db}, Site: s.url, Sites: sites}).Work(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "begun and not done", s.count("SELECT count(*) FROM link_pages WHERE NOT done"), 0)
	if html := s.one("SELECT rendered_content FROM messages WHERE message_id = $1", id); strings.Count(html, `class="message_embed"`) != 1 || !strings.Contains(html, ">/good<") {
		t.Errorf("the message is %s", html)
	}
}
