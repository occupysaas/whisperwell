package server

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestEditMessage(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei, id)
	m := b.say(ch, "Plan", "hello")
	path := "/messages/" + m
	a.refused("You don't have permission to edit this message", "PATCH", path, form("content", "new"))
	q := n.zulip(200, "POST", "/register", form("event_types", `["update_message","delete_message"]`, "client_capabilities", `{"bulk_message_deletion":true}`))
	edit := form("content", "hello @**|"+id+"**", "prev_content_sha256", fmt.Sprintf("%x", sha256.Sum256([]byte("hello"))), "topic", "Plan", "stream_id", ch)
	b.zulip(200, "PATCH", path, edit)
	b.zulip(400, "PATCH", path, edit)
	equal(t, "mention", n.find(`[["is","mentioned"]]`), m)
	history := n.zulip(200, "GET", path+"/history", "").at("message_history").([]any)
	equal(t, "initial", history[0].(object)["content"], "hello")
	equal(t, "previous", history[1].(object)["prev_content"], "hello")
	current := n.zulip(200, "GET", path, "").at("message").(object)
	equal(t, "last edit", current["last_edit_timestamp"], history[1].(object)["timestamp"])
	equal(t, "raw history", current["edit_history"].([]any)[0].(object)["prev_content"], "hello")
	events, last := n.nextEvents(q.at("queue_id").(string), number(q.at("last_event_id")))
	equal(t, "update", events[0].(map[string]any)["type"], "update_message")
	b.zulip(200, "PATCH", path, form("content", "bye"))
	equal(t, "removed", n.find(`[["is","mentioned"]]`), "")
	a.zulip(200, "PATCH", "/realm", form("message_edit_history_visibility_policy", "none"))
	n.zulip(400, "GET", path+"/history", "")
	hidden := n.zulip(200, "GET", path, "").at("message").(object)
	if _, ok := hidden["edit_history"]; ok || hidden["last_edit_timestamp"] == nil {
		t.Fatal(hidden)
	}
	a.zulip(200, "DELETE", path, "")
	events, _ = n.nextEvents(q.at("queue_id").(string), last)
	equal(t, "delete", fmt.Sprint(events[len(events)-1].(map[string]any)["message_ids"]), "["+m+"]")
	n.zulip(400, "GET", path, "")
}

func TestEditLimits(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada, s.mei)
	m := b.say(ch, "Plan", "hello")
	path := "/messages/" + m
	s.putIn(ch, id)
	n.refused("Invalid message(s)", "GET", path+"/history", "")
	n.refused("Invalid message(s)", "DELETE", path, "")
	b.zulip(404, "PATCH", path, form("topic", "Elsewhere"))
	s.exec("UPDATE messages SET sent_at=now()-interval '610 seconds' WHERE message_id=$1", m)
	b.zulip(200, "PATCH", path, form("content", "changed"))
	b.refused("The time limit for deleting this message has passed", "DELETE", path, "")
	s.exec("UPDATE messages SET sent_at=now()-interval '621 seconds' WHERE message_id=$1", m)
	b.refused("The time limit for editing this message has passed", "PATCH", path, form("content", "late"))
	b.refused("The time limit for deleting this message has passed", "DELETE", path, "")
	a.zulip(200, "PATCH", "/realm", form("message_content_delete_limit_seconds", "null", "message_edit_history_visibility_policy", "moves", "allow_message_editing", "false", "can_delete_own_message_group", newValue(s.systemGroup("everyone"))))
	b.refused("Your organization has turned off message editing", "PATCH", path, form("content", "late"))
	equal(t, "moves", fmt.Sprint(b.zulip(200, "GET", path, "").at("message", "edit_history")), "[]")
	initial := b.zulip(200, "GET", path+"/history", "").at("message_history").([]any)
	equal(t, "only the send", len(initial), 1)
	if _, ok := initial[0].(object)["content"]; ok {
		t.Fatal(initial)
	}
	s.exec("UPDATE channels SET archived=true WHERE channel_id=$1", ch)
	b.refused("Invalid message(s)", "DELETE", path, "")
	b.refused("Invalid message(s)", "PATCH", path, form("content", "closed"))
	s.exec("UPDATE channels SET archived=false WHERE channel_id=$1", ch)
	b.zulip(200, "DELETE", path, "")
}

func TestEditFiles(t *testing.T) {
	s := newFileSite(t, nil, nil)
	a, b := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	url, _ := uploaded(t, a.postFiles(200, filePart{name: "notes.txt", kind: "text/plain", body: []byte("notes")}))
	path := "/messages/" + a.say(ch, "Plan", linkTo(url))
	b.sees(url, "notes")
	detached := a.zulip(200, "PATCH", path, form("content", "bye")).at("detached_uploads").([]any)
	equal(t, "detached", len(detached), 1)
	b.missing(url)
	a.sees(url, "notes")
	a.zulip(200, "PATCH", path, form("content", linkTo(url)))
	b.sees(url, "notes")
	a.zulip(200, "DELETE", path, "")
	b.missing(url)
}

func TestEditTogether(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	m := b.say(ch, "Plan", "hello")
	path := "/json/messages/" + m
	results := make(chan int, 2)
	for _, text := range []string{"one", "two"} {
		go func() {
			status, _ := b.send("PATCH", path, form("content", text, "prev_content_sha256", fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))))
			results <- status
		}()
	}
	equal(t, "one winner", (<-results)+(<-results), 600)
	go func() { status, _ := a.send("POST", path+"/reactions", form("emoji_name", "like")); results <- status }()
	b.zulip(200, "DELETE", "/messages/"+m, "")
	if status := <-results; status != 200 && status != 400 {
		t.Fatal(status)
	}
	equal(t, "votes", s.one("SELECT count(*)::text FROM reactions WHERE message_id=$1", m), "0")
}

func TestEditDelayedQueue(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	q := b.zulip(200, "POST", "/register", form("event_types", `["message","delete_message"]`))
	m := a.tell(s.mei, "before")
	gone := a.tell(s.mei, "gone")
	a.zulip(200, "PATCH", "/messages/"+m, form("content", "after"))
	a.zulip(200, "DELETE", "/messages/"+gone, "")
	latest := a.tell(s.mei, "latest")
	last := number(q.at("last_event_id"))
	var got []string
	for len(got) < 3 {
		events, next := b.nextEvents(q.at("queue_id").(string), last)
		last = next
		for _, e := range events {
			item := e.(object)
			if item["type"] == "delete_message" {
				got = append(got, "deleted "+number(item["message_id"]))
				continue
			}
			post := item["message"].(object)
			got = append(got, post["content"].(string))
		}
	}
	equal(t, "late", fmt.Sprint(got), "[after deleted "+gone+" latest]")
	a.zulip(200, "DELETE", "/messages/"+latest, "")
	reg := b.zulip(200, "POST", "/register", form("event_types", `["message","update_message_flags"]`))
	equal(t, "newest", number(reg.at("max_message_id")), m)
	equal(t, "unread", unreadIDs(reg), m)
}

func TestEditChannelEvents(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	m := a.say(ch, "Plan", "old")
	next := a.say(ch, "Next", "next")
	for _, flag := range []string{"starred", "read"} {
		b.zulip(200, "POST", "/messages/flags", form("op", "add", "flag", flag, "messages", "["+m+"]"))
	}
	queue := func(c *client) reply {
		return c.zulip(200, "POST", "/register", form("event_types", `["stream","update_message"]`))
	}
	qa, qb := queue(a), queue(b)
	a.zulip(200, "PATCH", "/messages/"+m, form("content", "@**|"+s.mei+"**"))
	get := func(c *client, q reply) (object, string) {
		events, last := c.nextEvents(q.at("queue_id").(string), number(q.at("last_event_id")))
		return events[0].(object), last
	}
	sender, _ := get(a, qa)
	reader, last := get(b, qb)
	equal(t, "sender", fmt.Sprint(sender["flags"]), "[read]")
	equal(t, "reader", fmt.Sprint(reader["flags"]), "[read starred mentioned]")
	a.zulip(200, "DELETE", "/messages/"+m, "")
	events, _ := b.nextEvents(qb.at("queue_id").(string), last)
	event := events[0].(object)
	equal(t, "property", event["property"], "first_message_id")
	equal(t, "first", number(event["value"]), next)
	equal(t, "history", s.count("SELECT count(*) FROM message_history"), 0)
	equal(t, "audit", s.count("SELECT count(*) FROM audit_entries WHERE object_type='messages' AND action='deleted' AND changes::text NOT LIKE '%old%'"), 1)
}

func TestEditPermissions(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	bot := s.one(`INSERT INTO users(email,display_name,password_hash,bot_type,bot_owner_id)
 VALUES ('helper-bot@example.com','Helper','',1,$1) RETURNING user_id::text`, s.mei)
	s.putIn(ch, s.ada, s.mei, id, bot)
	path := "/messages/" + s.one("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES($1,$2,'Plan','hello') RETURNING message_id::text", ch, bot)
	b.refused("You don't have permission to edit this message", "PATCH", path, form("content", "other"))
	n.refused("You don't have permission to delete this message", "DELETE", path, "")
	b.zulip(200, "DELETE", path, "")
	path = "/messages/" + b.say(ch, "Plan", "hello")
	change := form("can_delete_own_message_group", newValue(s.systemGroup("nobody")))
	b.zulip(400, "PATCH", "/realm", change)
	a.zulip(200, "PATCH", "/realm", change)
	b.refused("You don't have permission to delete this message", "DELETE", path, "")
	a.zulip(200, "PATCH", "/streams/"+ch, form("can_delete_own_message_group", newValue(s.systemGroup("everyone"))))
	b.zulip(200, "DELETE", path, "")
}

// Someone who was away gets the present text, and the old one only if all may see it.
func TestEditEvents(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	read := func(q reply, n int) (all []object) {
		last := number(q.at("last_event_id"))
		for len(all) < n {
			events, next := b.nextEvents(q.at("queue_id").(string), last)
			last = next
			for _, e := range events {
				all = append(all, e.(object))
			}
		}
		return all
	}
	register := func() reply {
		return b.zulip(200, "POST", "/register", form("event_types", `["message","update_message","realm"]`))
	}
	q := register()
	path := "/messages/" + a.tell(s.mei, "one")
	a.zulip(200, "PATCH", path, form("content", "two"))
	a.zulip(200, "PATCH", path, form("content", "three"))
	all := read(q, 3)
	post := all[0]["message"].(object)
	equal(t, "sent", post["content"], "three")
	if _, ok := post["edit_history"]; ok {
		t.Error("the edits have events of their own")
	}
	for i, old := range []string{"one", "two"} {
		equal(t, "new", all[i+1]["content"], "three")
		equal(t, "old", all[i+1]["orig_content"], old)
	}
	q = register()
	a.zulip(200, "PATCH", path, form("content", "four"))
	a.zulip(200, "PATCH", "/realm", form("message_edit_history_visibility_policy", "moves"))
	all = read(q, 2)
	equal(t, "new", all[0]["content"], "four")
	if _, ok := all[0]["orig_content"]; ok {
		t.Error("the old text is hidden")
	}
	equal(t, "setting", fmt.Sprint(all[1]["op"], all[1]["property"], all[1]["value"]), "updatemessage_edit_history_visibility_policymoves")
}
