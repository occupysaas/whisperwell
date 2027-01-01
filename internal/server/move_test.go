// Adapted from Zulip: zerver/tests/test_message_move_topic.py and
// zerver/tests/test_message_move_stream.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP tests against PostgreSQL.

package server

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestMoveModes(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	first := b.say(ch, "Plan", "one")
	mid := b.say(ch, "plan", "two")
	last := a.say(ch, "Plan", "three")
	path := "/messages/" + mid
	b.zulip(200, "PATCH", path, form("topic", "Next", "content", "changed", "propagate_mode", "change_later", "send_notification_to_new_thread", "false"))
	equal(t, "earlier", s.one("SELECT topic FROM messages WHERE message_id=$1", first), "Plan")
	equal(t, "later", s.one("SELECT topic FROM messages WHERE message_id=$1", last), "Next")
	b.zulip(200, "PATCH", path, form("topic", "Plan", "propagate_mode", "change_one", "send_notification_to_new_thread", "false"))
	a.zulip(200, "PATCH", "/realm", form("message_edit_history_visibility_policy", "moves"))
	b.zulip(200, "PATCH", path, form("topic", "✔ Plan", "propagate_mode", "change_all"))
	equal(t, "resolved", s.one("SELECT topic FROM messages WHERE message_id=$1", first), "✔ Plan")
	h := b.zulip(200, "GET", path+"/history", "").at("message_history").([]any)
	equal(t, "moves", len(h), 4)
	for _, item := range h {
		if _, ok := item.(object)["content"]; ok {
			t.Fatal(item)
		}
	}
}

func TestMoveAccess(t *testing.T) {
	for _, shared := range []string{"true", "false"} {
		t.Run(shared, func(t *testing.T) {
			s, a, b, n, id := newPeopleSite(t)
			ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", shared)
			dest := s.newChannel(a, "Coffee", "invite_only", "true", "history_public_to_subscribers", shared)
			s.putIn(ch, s.ada, s.mei)
			m := a.say(ch, "Plan", "apricots")
			s.putIn(dest, s.ada, id)
			path := "/messages/" + m
			q := b.zulip(200, "POST", "/register", form("event_types", `["delete_message"]`))
			u := n.zulip(200, "POST", "/register", form("event_types", `["update_message"]`))
			a.zulip(200, "PATCH", path, form("stream_id", dest, "topic", "Next", "send_notification_to_old_thread", "true"))
			for _, suffix := range []string{"", "/history"} {
				b.zulip(400, "GET", path+suffix, "")
				n.zulip(200, "GET", path+suffix, "")
			}
			const search = `[["search","apricots"]]`
			equal(t, "lost", b.find(search), "")
			equal(t, "gained", n.find(search), m)
			equal(t, "read", n.find(`[["is","unread"],["search","apricots"]]`), "")
			for _, v := range []struct {
				c    *client
				q    reply
				kind string
			}{{b, q, "delete_message"}, {n, u, "update_message"}} {
				ev, _ := v.c.nextEvents(v.q.at("queue_id").(string), number(v.q.at("last_event_id")))
				equal(t, "event", ev[0].(object)["type"], v.kind)
			}
		})
	}
}

func TestMoveLimits(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada, s.mei)
	m := b.say(ch, "Plan", "old")
	path := "/messages/" + m
	s.exec("UPDATE messages SET sent_at=now()-interval '8 days' WHERE message_id=$1", m)
	b.refused("The time limit for editing this message's topic has passed.", "PATCH", path, form("topic", "Next"))
	b.refused("The time limit for editing this message's channel has passed", "PATCH", path, form("stream_id", dest))
	b.refused("The time limit for moving this topic has passed.", "PATCH", path, form("topic", "Next", "propagate_mode", "change_all"))
	b.say(ch, "Plan", "new")
	equal(t, "partial", b.zulip(400, "PATCH", path, form("topic", "Next", "propagate_mode", "change_all")).at("code"), "MOVE_MESSAGES_TIME_LIMIT_EXCEEDED")
	b.zulip(200, "PATCH", path, form("topic", "✔ Plan", "propagate_mode", "change_all"))
	a.zulip(200, "PATCH", path, form("stream_id", dest, "propagate_mode", "change_all"))
}

func TestMoveLarge(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada)
	s.putIn(dest, s.ada)
	m := a.say(ch, "Plan", "first")
	s.exec("INSERT INTO messages(channel_id,sender_id,topic,content,client) SELECT $1,$2,'Plan','tea','test' FROM generate_series(1,2000)", ch, s.ada)
	a.zulip(200, "PATCH", "/messages/"+m, form("stream_id", dest, "propagate_mode", "change_all", "send_notification_to_new_thread", "false"))
	equal(t, "all", s.one("SELECT count(*) FROM messages WHERE channel_id=$1", dest), "2001")
}

func TestMovePermissions(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada, s.mei)
	s.putIn(dest, s.ada, s.mei)
	path := "/messages/" + b.say(ch, "Plan", "first")
	nobody := newValue(s.systemGroup("nobody"))
	a.zulip(200, "PATCH", "/realm", form("can_move_messages_between_channels_group", nobody, "can_move_messages_between_topics_group", nobody, "can_resolve_topics_group", nobody))
	for _, body := range []string{form("topic", "Next"), form("topic", "✔ Plan"), form("stream_id", dest)} {
		b.zulip(400, "PATCH", path, body)
	}
	s.exec("UPDATE channels SET can_move_messages_out_of_channel_group=system_group('role:everyone'),can_resolve_topics_group=system_group('role:everyone') WHERE channel_id=$1", ch)
	s.exec("UPDATE channels SET can_move_messages_within_channel_group=system_group('role:everyone'),can_send_message_group=system_group('role:nobody') WHERE channel_id=$1", dest)
	body := form("stream_id", dest, "topic", "Next")
	b.refused("You do not have permission to post in this channel.", "PATCH", path, body)
	s.exec("UPDATE channels SET can_send_message_group=system_group('role:everyone'),can_create_topic_group=system_group('role:nobody') WHERE channel_id=$1", dest)
	b.refused("You do not have permission to create new topics in this channel.", "PATCH", path, body)
	s.exec("UPDATE channels SET archived=true WHERE channel_id=$1", dest)
	b.zulip(400, "PATCH", path, body)
	s.exec("UPDATE channels SET archived=false,can_create_topic_group=system_group('role:everyone') WHERE channel_id=$1", dest)
	b.zulip(200, "PATCH", path, form("topic", "✔ Plan"))
	b.zulip(200, "PATCH", path, form("topic", "Plan", "propagate_mode", "change_all"))
	equal(t, "undo", s.one("SELECT count(*) FROM messages WHERE resolution_notice"), "0")
	b.zulip(200, "PATCH", path, body)
	s.exec("UPDATE channels SET archived=true WHERE channel_id=$1", dest)
	b.zulip(400, "PATCH", path, form("topic", "Done"))
}

func TestMoveGuest(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	id := s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	dest := s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada)
	old := a.say(ch, "Plan", "old")
	s.putIn(ch, id)
	s.putIn(dest, id)
	path := "/messages/" + a.say(ch, "Plan", "new")
	guest.zulip(400, "PATCH", path, form("stream_id", dest))
	guest.zulip(200, "PATCH", path, form("topic", "Next", "propagate_mode", "change_all"))
	equal(t, "hidden", s.one("SELECT topic FROM messages WHERE message_id=$1", old), "Plan")
}

func TestMoveTogether(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee")
	for _, c := range []string{ch, dest} {
		s.putIn(c, s.ada, s.mei)
	}
	first := a.say(ch, "One", "one")
	second := b.say(dest, "Two", "two")
	results := make(chan int, 3)
	for m, to := range map[string]string{first: dest, second: ch} {
		go func() {
			status, _ := a.send("PATCH", "/json/messages/"+m, form("stream_id", to, "propagate_mode", "change_all", "send_notification_to_new_thread", "false"))
			results <- status
		}()
	}
	go func() {
		status, _ := b.send("POST", "/json/messages", form("type", "channel", "to", ch, "topic", "One", "content", "three"))
		results <- status
	}()
	for range 3 {
		equal(t, "completed", <-results, 200)
	}
	equal(t, "moved", s.one("SELECT channel_id FROM messages WHERE message_id=$1", first), dest)
	equal(t, "other", s.one("SELECT channel_id FROM messages WHERE message_id=$1", second), ch)
	equal(t, "sent once", s.one("SELECT count(*) FROM messages WHERE content='three'"), "1")
}

func TestMoveFile(t *testing.T) {
	s := newFileSite(t, nil, nil)
	a, b := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ch := s.newChannel(a, "Tea", "invite_only", "true")
	dest := s.newChannel(a, "Coffee", "invite_only", "true")
	s.putIn(ch, s.ada, s.mei)
	s.putIn(dest, s.ada)
	url, _ := uploaded(t, a.postFiles(200, filePart{name: "notes.txt", kind: "text/plain", body: []byte("notes")}))
	path := "/messages/" + a.say(ch, "Plan", linkTo(url))
	b.sees(url, "notes")
	a.zulip(200, "PATCH", path, form("stream_id", dest))
	b.missing(url)
	a.zulip(200, "PATCH", path, form("stream_id", ch))
	b.sees(url, "notes")
}

func TestMoveMerge(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	m := a.say(ch, "Plan", "one")
	b.say(ch, "Next", "two")
	s.exec("SELECT set_topic($1,$2,'Plan',3::smallint),set_topic($1,$2,'Next',1::smallint),set_topic($3,$2,'Plan',1::smallint)", s.mei, ch, s.ada)
	a.zulip(200, "PATCH", "/messages/"+m, form("topic", "Next", "propagate_mode", "change_all"))
	equal(t, "follow wins", s.one("SELECT policy FROM user_topics WHERE channel_id=$1 AND user_id=$2 AND topic='Next'", ch, s.mei), "3")
	equal(t, "inherit beats mute", s.one("SELECT count(*) FROM user_topics WHERE channel_id=$1 AND user_id=$2", ch, s.ada), "0")
}

func TestMoveNotices(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei, id)
	b.zulip(200, "PATCH", "/settings", form("resolved_topic_notice_auto_read_policy", "always"))
	n.zulip(200, "PATCH", "/settings", form("resolved_topic_notice_auto_read_policy", "never"))
	m := b.say(ch, "Plan", "one")
	a.zulip(200, "PATCH", "/messages/"+m, form("topic", "✔ Plan", "propagate_mode", "change_all"))
	notice := s.one("SELECT message_id FROM messages WHERE resolution_notice")
	const unread = `[["is","unread"],["search","resolved"]]`
	equal(t, "always", b.find(unread), "")
	equal(t, "never", n.find(unread), notice)
	equal(t, "actor", a.find(unread), "")
}

func TestMoveUnlimited(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada, s.mei)
	m := b.say(ch, "Plan", "old")
	s.exec("UPDATE messages SET sent_at=now()-interval '10 days' WHERE message_id=$1", m)
	a.zulip(200, "PATCH", "/realm", form("move_messages_within_stream_limit_seconds", "null", "move_messages_between_streams_limit_seconds", "null"))
	b.zulip(200, "PATCH", "/messages/"+m, form("topic", "Next", "stream_id", dest))
}

func TestMoveReadState(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	from := s.newChannel(a, "Tea", "invite_only", "true")
	to := s.newChannel(a, "Coffee", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(from, s.ada, s.mei, id)
	m := a.say(from, "Plan", "one")
	path := "/messages/" + m
	b.zulip(200, "POST", path+"/reactions", form("emoji_name", "like"))
	b.zulip(200, "POST", "/messages/flags", form("messages", "["+m+"]", "op", "add", "flag", "starred"))
	s.putIn(to, s.ada, s.mei)
	count := func(c *client) string {
		return number(c.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["message","update_message_flags"]`)).at("unread_msgs", "count"))
	}
	equal(t, "before", count(n), "1")
	a.zulip(200, "PATCH", path, form("stream_id", to, "send_notification_to_new_thread", "false"))
	equal(t, "lost", count(n), "0")
	equal(t, "kept", count(b), "1")
	equal(t, "star", b.find(`[["is","starred"]]`), m)
	equal(t, "reaction", len(b.zulip(200, "GET", path, "").at("message", "reactions").([]any)), 1)
}

func TestMoveBoundaries(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	modID := s.addUser("omar@example.com", "Omar Diaz", auth.Moderator)
	mod := s.signIn("omar@example.com")
	ch := s.newChannel(a, "Tea")
	dest := s.newChannel(a, "Coffee", "topics_policy", "disable_empty_topic")
	s.putIn(ch, s.ada, s.mei, modID)
	s.putIn(dest, s.ada, s.mei, modID)
	path := "/messages/" + b.say(ch, "", "empty")
	for _, topic := range []string{"✔ ", "✔ general chat"} {
		b.refused("General chat cannot be marked as resolved", "PATCH", path, form("topic", topic))
	}
	b.zulip(400, "PATCH", path, form("stream_id", dest))
	b.refused("Cannot change message content while changing channel", "PATCH", path, form("stream_id", dest, "content", "changed"))
	a.zulip(200, "PATCH", "/realm", form("move_messages_within_stream_limit_seconds", "60", "move_messages_between_streams_limit_seconds", "120"))
	m := b.say(ch, "Plan", "old")
	path = "/messages/" + m
	s.exec("UPDATE messages SET sent_at=now()-interval '81 seconds' WHERE message_id=$1", m)
	b.zulip(400, "PATCH", path, form("topic", "Next", "stream_id", dest, "propagate_mode", "change_all"))
	s.exec("UPDATE messages SET sent_at=now()-interval '79 seconds' WHERE message_id=$1", m)
	b.zulip(200, "PATCH", path, form("topic", "Next"))
	s.exec("UPDATE messages SET sent_at=now()-interval '141 seconds' WHERE message_id=$1", m)
	b.zulip(400, "PATCH", path, form("stream_id", dest))
	mod.zulip(200, "PATCH", path, form("topic", "Done", "stream_id", dest))
}

func TestMovedTime(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Times")
	s.putIn(ch, s.ada)
	long := strings.Repeat("a", 60)
	for _, c := range []struct {
		from, to string
		moved    bool
	}{
		{"Plan", "✔ Plan", false}, {"✔ Plan", "Plan", false}, {long, "✔ " + long, false},
		{"Plan", "Next", true}, {"✔ Plan", "✔ ✔ Plan", true}, {"✔ Plan", "Next", true},
	} {
		id := s.one("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES ($1,$2,$3,'x') RETURNING message_id::text", ch, s.ada, c.from)
		a.zulip(200, "PATCH", "/messages/"+id, form("topic", c.to))
		m := a.zulip(200, "GET", "/messages/"+id, "").at("message").(object)
		equal(t, c.from+" to "+c.to+" moved", m["last_moved_timestamp"] != nil, c.moved)
		equal(t, c.from+" to "+c.to+" edited", m["last_edit_timestamp"] != nil, false)
	}
}

// What the mover can't see still counts for the others.
func TestMoveHidden(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada)
	a.say(ch, "Plan", "before")
	a.say(ch, "Next", "before")
	s.putIn(ch, s.mei)
	m := b.say(ch, "Plan", "after")
	s.exec("SELECT set_topic($1,$2,'Plan',1::smallint),set_topic($1,$2,'Next',3::smallint)", s.ada, ch)
	b.zulip(200, "PATCH", "/messages/"+m, form("topic", "Next", "propagate_mode", "change_all"))
	policy := "SELECT policy FROM user_topics WHERE channel_id=$1 AND user_id=$2 AND topic=$3"
	equal(t, "the new topic is still followed", s.one(policy, ch, s.ada, "Next"), "3")
	equal(t, "the old topic is still muted", s.one(policy, ch, s.ada, "Plan"), "1")
}

func TestMoveAdministrators(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch, dest := s.newChannel(a, "Tea"), s.newChannel(a, "Coffee")
	s.putIn(ch, s.ada, s.mei)
	s.putIn(dest, s.ada, s.mei)
	nobody := newValue(s.systemGroup("nobody"))
	a.zulip(200, "PATCH", "/realm", form("can_move_messages_between_channels_group", nobody, "can_move_messages_between_topics_group", nobody, "can_resolve_topics_group", nobody))
	one, two := "/messages/"+b.say(ch, "Plan", "one"), "/messages/"+b.say(ch, "Plan", "two")
	a.zulip(200, "PATCH", one, form("topic", "Next"))
	a.zulip(200, "PATCH", one, form("stream_id", dest))
	b.zulip(400, "PATCH", two, form("topic", "Next"))
	s.exec("UPDATE channels SET can_administer_channel_group=system_group('role:everyone') WHERE channel_id=$1", ch)
	b.zulip(200, "PATCH", two, form("topic", "Next"))
	b.zulip(400, "PATCH", two, form("topic", "✔ Next"))
	b.zulip(200, "PATCH", two, form("stream_id", dest))
}

func TestMoveMentions(t *testing.T) {
	s, a, b, n, id := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei, id)
	b.say(ch, "Plan", "old writer")
	n.say(ch, "Next", "new writer")
	m := a.say(ch, "Plan", "text")
	a.zulip(200, "PATCH", "/messages/"+m, form("topic", "Next", "content", "@**topic** hello"))
	equal(t, "old topic", b.find(`[["is","mentioned"]]`), "")
	equal(t, "new topic", n.find(`[["is","mentioned"]]`), m)
}

func TestResolveAgain(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea")
	s.putIn(ch, s.ada, s.mei)
	one, two := a.say(ch, "Plan", "one"), a.say(ch, "Plan", "two")
	s.exec("INSERT INTO user_mutes(user_id,muted) SELECT $1,user_id FROM users WHERE server_bot='notices'", s.mei)
	b.zulip(200, "PATCH", "/settings", form("resolved_topic_notice_auto_read_policy", "never"))
	a.zulip(200, "PATCH", "/messages/"+two, form("topic", "✔ Plan"))
	equal(t, "muted", s.one("SELECT ($1=ANY(muted_by))::text FROM messages WHERE resolution_notice", s.mei), "true")
	a.zulip(200, "PATCH", "/messages/"+one, form("topic", "✔ Plan", "propagate_mode", "change_all"))
	equal(t, "notices", s.one("SELECT count(*) FROM messages WHERE resolution_notice"), "0")
}

// What each person has read stays so, whatever lies between the messages.
func TestMoveKeepsRead(t *testing.T) {
	s, a, _, _, id := newPeopleSite(t)
	random := rand.New(rand.NewPCG(3, 4))
	for round := range 6 {
		from, to := s.newChannel(a, fmt.Sprint("From ", round)), s.newChannel(a, fmt.Sprint("To ", round))
		s.putIn(from, s.ada, s.mei)
		s.putIn(to, s.ada, id)
		places := []string{from, from, to}
		for range 60 {
			i := random.IntN(3)
			s.exec("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES ($1,(SELECT user_id FROM users WHERE server_bot='notices'),$2,'x')", places[i], []string{"Plan", "Other", "There"}[i])
		}
		for _, p := range []string{s.ada, s.mei, id} {
			s.exec("SELECT mark_read($1,ARRAY(SELECT message_id FROM messages WHERE channel_id IN ($2,$3) AND message_id*7919%11<$4))", p, from, to, random.IntN(12))
			s.exec("SELECT mark_unread($1,ARRAY(SELECT message_id FROM messages WHERE channel_id IN ($2,$3) AND message_id*104729%13<$4))", p, from, to, random.IntN(4))
		}
		unread := func(p string) string {
			return s.one("SELECT coalesce(string_agg(q::text,' ' ORDER BY q),'') FROM unread_among($1,ARRAY(SELECT message_id FROM messages WHERE channel_id=$2)) q", p, to)
		}
		wanted := map[string]string{}
		for _, p := range []string{s.ada, id} {
			// Someone new to the messages has them as read.
			wanted[p] = s.one(`SELECT coalesce(string_agg(q::text,' ' ORDER BY q),'') FROM unread_among($1,
 ARRAY(SELECT message_id FROM messages WHERE channel_id=$2 OR channel_id=$3 AND topic='Plan')) q`, p, to, from)
		}
		first := s.one("SELECT min(message_id)::text FROM messages WHERE channel_id=$1 AND topic='Plan'", from)
		a.zulip(200, "PATCH", "/messages/"+first, form("stream_id", to, "propagate_mode", "change_all", "send_notification_to_new_thread", "false"))
		for p, want := range wanted {
			equal(t, fmt.Sprint("round ", round, ", person ", p), unread(p), want)
		}
		equal(t, "overlapping ranges", s.one("SELECT count(*)::text FROM read_ranges a JOIN read_ranges b USING(user_id,place) WHERE a.first<b.first AND a.last>=b.first"), "0")
	}
}

func TestMoveWhileAway(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	from, to := s.newChannel(a, "Tea"), s.newChannel(a, "Coffee")
	s.putIn(from, s.ada)
	s.putIn(to, s.ada, s.mei)
	old := a.say(from, "Plan", "older")
	kept := a.say(to, "Plan", "unread before")
	s.exec("UPDATE users SET active=false WHERE user_id=$1", s.mei)
	a.say(to, "Plan", "sent meanwhile")
	a.zulip(200, "PATCH", "/messages/"+old, form("stream_id", to, "send_notification_to_new_thread", "false"))
	s.exec("UPDATE users SET active=true WHERE user_id=$1", s.mei)
	equal(t, "unread", s.one("SELECT string_agg(q::text,' ') FROM unread_among($1,ARRAY(SELECT message_id FROM messages)) q", s.mei), kept)
}

func TestResolveHiddenNotice(t *testing.T) {
	s, a, b, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada, s.mei)
	mine, other := b.say(ch, "Plan", "one"), a.say(ch, "Plan", "two")
	b.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Tea"]`))
	a.zulip(200, "PATCH", "/messages/"+other, form("topic", "✔ Plan"))
	s.putIn(ch, s.mei)
	b.zulip(200, "PATCH", "/messages/"+mine, form("topic", "✔ Plan"))
	equal(t, "notices", s.one("SELECT count(*)::text FROM messages WHERE resolution_notice"), "2")
}

// Someone who came later can't find out from their own settings that a topic had older messages.
func TestMoveTellsNothingOfOlderMessages(t *testing.T) {
	s, a, _, noam, noamID := newPeopleSite(t)
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada)
	a.say(ch, "Old", "before")
	a.say(ch, "Older", "before too")
	s.putIn(ch, noamID)
	for from, to := range map[string]string{"Old": "New", "Fresh": "Older"} {
		m := noam.say(ch, from, "mine")
		s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
		s.exec("SELECT set_topic($1::bigint,$2::bigint,$3,1::smallint)", noamID, ch, from)
		noam.zulip(200, "PATCH", "/messages/"+m, form("topic", to, "propagate_mode", "change_all"))
		// As if all of the topic had moved to one that is new.
		equal(t, "settings of "+from, s.one("SELECT coalesce(string_agg(topic||' '||policy, ',' ORDER BY topic),'') FROM user_topics WHERE user_id=$1::bigint", noamID), to+" 1")
	}
}

// Nor from what others move.
func TestMoveTellsOthersNothingOfOlderMessages(t *testing.T) {
	s, a, _, noam, noamID := newPeopleSite(t)
	ch := s.newChannel(a, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada)
	a.say(ch, "Old", "before")
	a.say(ch, "Older", "before too")
	s.putIn(ch, noamID)
	settings := func() string {
		return s.one("SELECT coalesce(string_agg(topic||' '||policy, ',' ORDER BY topic),'') FROM user_topics WHERE user_id=$1::bigint", noamID)
	}
	for from, to := range map[string]string{"Old": "New", "Fresh": "Older"} {
		m := noam.say(ch, from, "mine")
		s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
		s.exec("SELECT set_topic($1::bigint,$2::bigint,$3,1::smallint)", noamID, ch, from)
		a.zulip(200, "PATCH", "/messages/"+m, form("topic", to, "propagate_mode", "change_one"))
		equal(t, "settings of "+from, settings(), to+" 1")
	}
	// Something that they can read stays, so their setting does too.
	noam.say(ch, "Both", "stays")
	m := noam.say(ch, "Both", "goes")
	s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
	s.exec("SELECT set_topic($1::bigint,$2::bigint,'Both',1::smallint)", noamID, ch)
	a.zulip(200, "PATCH", "/messages/"+m, form("topic", "Part", "propagate_mode", "change_one"))
	equal(t, "what stays", strings.Contains(settings(), "Both 1"), true)

	// What moves to another channel tells no more.
	coffee := s.newChannel(a, "Coffee")
	s.putIn(coffee, s.ada, noamID)
	a.say(ch, "Gone", "before")
	s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
	s.exec("SELECT set_topic($1::bigint,$2::bigint,'Gone',1::smallint)", noamID, ch)
	hidden := s.one("SELECT message_id FROM messages WHERE topic='Gone'")
	a.say(ch, "Gone", "stays")
	s.exec("UPDATE channel_times SET after=(SELECT max(message_id) FROM messages) WHERE user_id=$1::bigint AND channel_id=$2::bigint", noamID, ch)
	a.zulip(200, "PATCH", "/messages/"+hidden, form("stream_id", coffee, "propagate_mode", "change_one"))
	equal(t, "nothing that they saw has moved", settings(), "Gone 1")

	s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
	a.say(ch, "Whole", "before")
	s.exec("SELECT set_topic($1::bigint,$2::bigint,'Whole',1::smallint)", noamID, ch)
	s.exec("UPDATE channel_times SET after=(SELECT max(message_id) FROM messages) WHERE user_id=$1::bigint AND channel_id=$2::bigint", noamID, ch)
	a.zulip(200, "PATCH", "/messages/"+s.one("SELECT message_id FROM messages WHERE topic='Whole'"), form("stream_id", coffee, "propagate_mode", "change_all"))
	equal(t, "nor has all of a topic", settings(), "Whole 1")

	// Whoever left still follows what others make of their messages.
	noam.say(ch, "Split", "stays")
	m = noam.say(ch, "Split", "goes")
	noam.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Tea")))
	s.exec("DELETE FROM user_topics WHERE user_id=$1::bigint", noamID)
	a.zulip(200, "PATCH", "/messages/"+m, form("stream_id", coffee, "topic", "Alone", "propagate_mode", "change_one"))
	equal(t, "who left", settings(), "Alone 3")
}
