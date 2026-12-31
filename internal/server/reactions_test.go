package server

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/access"
)

func TestMessageReactions(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	channel := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "true")
	s.putIn(channel, s.ada)
	id := ada.say(channel, "test", "hello")
	path := "/messages/" + id + "/reactions"
	like := form("emoji_name", "like")
	mei.refused("Invalid message(s)", "POST", path, like)
	s.putIn(channel, s.mei)
	reg := ada.zulip(200, "POST", "/register", form("event_types", `["reaction"]`))
	ada.zulip(200, "POST", path, like)
	events, _ := ada.nextEvents(reg.at("queue_id").(string), number(reg.at("last_event_id")))
	equal(t, "code", events[0].(map[string]any)["emoji_code"], "1f44d")
	mei.zulip(200, "POST", path, form("emoji_name", "+1"))
	ada.zulip(400, "POST", path, like)
	equal(t, "found", ada.find(`[["has","reaction"]]`), id)
	r := ada.zulip(200, "GET", "/messages/"+id, "")
	equal(t, "alias", r.at("message", "reactions", 1, "emoji_name"), "like")
	ada.zulip(200, "DELETE", path, form("emoji_code", "1f44d"))
	mei.zulip(200, "DELETE", path, like)
	equal(t, "removed", ada.find(`[["has","reaction"]]`), "")

	// A new message arrives as it was sent, also if someone has reacted meanwhile.
	// The reaction comes in its own event, and would count twice otherwise.
	reg = mei.zulip(200, "POST", "/register", form("event_types", `["message","reaction"]`))
	id = ada.say(channel, "test", "again")
	ada.zulip(200, "POST", "/messages/"+id+"/reactions", like)
	events, _ = mei.nextEvents(reg.at("queue_id").(string), number(reg.at("last_event_id")))
	equal(t, "new message", len(events[0].(map[string]any)["message"].(map[string]any)["reactions"].([]any)), 0)
}

func emojiForm(t *testing.T) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	p, err := w.CreateFormFile("filename", "test.png")
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(p, image.NewRGBA(image.Rect(0, 0, 8, 4))); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), b.Bytes()
}

func (c *client) emoji(status int, name string) {
	c.site.t.Helper()
	contentType, data := emojiForm(c.site.t)
	old := c.header
	defer func() { c.header = old }()
	c.header = old.Clone()
	c.header.Set("Content-Type", contentType)
	c.want(status, "POST", "/json/realm/emoji/"+name, string(data))
}

func TestCustomEmoji(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	mei.emoji(400, "like")
	mei.emoji(200, "wave_test")
	info := ada.zulip(200, "GET", "/realm/emoji", "").at("emoji").(map[string]any)
	for id, v := range info {
		url := v.(map[string]any)["source_url"].(string)
		mei.zulip(200, "DELETE", "/realm/emoji/wave_test", "")
		mei.emoji(200, "wave_test")
		reg := ada.zulip(200, "POST", "/register", form("event_types", `["realm_emoji"]`))
		equal(t, "old", reg.at("realm_emoji", id, "deactivated"), true)
		equal(t, "both", len(reg.at("realm_emoji").(map[string]any)), 2)
		status, headers, body := s.anonymous().open("GET", url, nil)
		equal(t, "public", status, 200)
		wantSecurity(t, headers)
		equal(t, "type", headers.Get("Content-Type"), "image/png")
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "one", len(info), 1)
}

func TestReactionsTogether(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	id := ada.tell(s.mei, "hello")
	path := "/json/messages/" + id + "/reactions"
	result := make(chan int, 2)
	vote := func(c *client, name string) {
		status, _ := c.send("POST", path, form("emoji_name", name))
		result <- status
	}
	go vote(ada, "like")
	go vote(mei, "+1")
	for range 2 {
		equal(t, "vote", <-result, 200)
	}
	equal(t, "one name", s.count("SELECT count(DISTINCT emoji_name) FROM reactions"), 1)
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "DELETE FROM messages WHERE message_id=$1", id); err != nil {
		t.Fatal(err)
	}
	go vote(ada, "heart")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	equal(t, "gone", <-result, 400)
	equal(t, "nothing left", s.count("SELECT count(*) FROM reactions"), 0)
}

func TestReactionAccess(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	channel := s.newChannel(ada, "Secret", "invite_only", "true")
	s.putIn(channel, s.ada, s.mei)
	id := ada.say(channel, "test", "hello")
	path := "/messages/" + id + "/reactions"
	reg := mei.zulip(200, "POST", "/register", form("event_types", `["reaction"]`))
	ada.zulip(200, "POST", path, form("emoji_name", "like"))
	s.exec("UPDATE subscriptions SET active=false WHERE user_id=$1 AND channel_id=$2", s.mei, channel)
	// A later event that Mei may still see marks the end of the wait.
	dm := ada.tell(s.mei, "hello")
	ada.zulip(200, "POST", "/messages/"+dm+"/reactions", form("emoji_name", "heart"))
	list, _ := mei.nextEvents(reg.at("queue_id").(string), number(reg.at("last_event_id")))
	equal(t, "only one", len(list), 1)
	equal(t, "direct", number(list[0].(map[string]any)["message_id"]), dm)
	s.exec("UPDATE channels SET archived=true WHERE channel_id=$1", channel)
	for _, method := range []string{"POST", "DELETE"} {
		ada.refused("Invalid message(s)", method, path, form("emoji_name", "like"))
	}
}

func TestOldEmojiVotes(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, _ := newPeopleSite(t)
	path := "/messages/" + ada.tell(s.mei, "test") + "/reactions"
	reg := ada.zulip(200, "POST", "/register", form("event_types", `["realm_emoji"]`, "client_capabilities", `{"individual_emoji_changes":true}`))
	queue := reg.at("queue_id").(string)
	mei.emoji(200, "test_wave")
	list, last := ada.nextEvents(queue, number(reg.at("last_event_id")))
	add := list[0].(map[string]any)
	equal(t, "add", add["op"], "add")
	id := add["emoji"].(map[string]any)["id"].(string)
	name := form("emoji_name", "test_wave")
	mei.zulip(200, "POST", path, name)
	shown := func() string {
		return ada.zulip(200, "POST", "/messages/render", form("content", ":test_wave:")).at("rendered").(string)
	}
	if html := shown(); !strings.Contains(html, `<img alt=":test_wave:" class="emoji" src="/user_avatars/1/emoji/images/`) {
		t.Error(html)
	}
	noam.zulip(400, "DELETE", "/realm/emoji/test_wave", "")
	ada.zulip(200, "DELETE", "/realm/emoji/test_wave", "")
	equal(t, "deleted", shown(), "<p>:test_wave:</p>")
	list, _ = ada.nextEvents(queue, last)
	off := list[0].(map[string]any)
	equal(t, "update", off["op"], "update_one")
	equal(t, "id", off["emoji_id"], id)
	old := form("emoji_name", "test_wave", "emoji_code", id, "reaction_type", "realm_emoji")
	ada.zulip(200, "POST", path, old)
	mei.emoji(200, "test_wave")
	mei.zulip(200, "POST", path, name)
	equal(t, "two pictures", s.count("SELECT count(DISTINCT emoji_code) FROM reactions"), 2)
	mei.zulip(200, "DELETE", path, old)
	ada.zulip(200, "DELETE", path, old)
	ada.refused("This custom emoji has been deactivated.", "POST", path, old)
}

func TestReactionPage(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	first := ada.tell(s.mei, "one")
	second := ada.tell(s.mei, "two")
	empty := ada.tell(s.mei, "three")
	s.exec(`INSERT INTO reactions (message_id, user_id, emoji_name, emoji_code, reaction_type)
		SELECT m.message_id, m.sender_id, 'emoji' || n, n::text, 'realm_emoji'
		FROM messages m CROSS JOIN generate_series(1, 2000) AS g(n)
		WHERE m.message_id IN ($1, $2) ORDER BY g.n`, first, second)
	page := ada.zulip(200, "GET", "/messages?"+form("anchor", "newest", "num_before", "2", "narrow", `[["has","reaction"]]`), "")
	for i, id := range []string{first, second} {
		equal(t, "message", number(page.at("messages", i, "id")), id)
		equal(t, "first", page.at("messages", i, "reactions", 0, "emoji_code"), "1")
		equal(t, "last", page.at("messages", i, "reactions", 1999, "emoji_code"), "2000")
	}
	equal(t, "without", ada.find(`[{"operator":"has","operand":"reaction","negated":true}]`), empty)
}

// The server asks for the body after checking the permission the first time.
func TestEmojiPermissionDuringUpload(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ready := make(chan struct{})
	trace := &httptrace.ClientTrace{Got100Continue: func() { close(ready) }}
	ctx := httptrace.WithClientTrace(t.Context(), trace)
	reader, writer := io.Pipe()
	defer writer.Close()
	kind, data := emojiForm(t)
	req, err := http.NewRequestWithContext(ctx, "POST", s.url+"/json/realm/emoji/wave_test", reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Expect", "100-continue")
	done := make(chan int, 1)
	go func() {
		res, err := mei.http.Do(req)
		if err != nil {
			done <- 0
			return
		}
		res.Body.Close()
		done <- res.StatusCode
	}()
	select {
	case status := <-done:
		t.Fatalf("answered before upload: %d", status)
	case <-ready:
	}
	ada.permit(204, access.AddCustomEmoji, s.systemGroup("owners"))
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	equal(t, "denied", <-done, 400)
	equal(t, "no emoji", s.count("SELECT count(*) FROM realm_emoji"), 0)
}
