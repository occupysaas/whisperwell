// Adapted from Zulip: zerver/tests/test_scheduled_messages.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP tests against PostgreSQL, and our own rules.

package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/people"
)

func TestScheduledMessages(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	const site = "https://chat.example.com"
	posts := &messages.Service{DB: s.db, People: &people.Service{DB: s.db, Auth: &auth.Service{DB: s.db, Origin: func(*http.Request) string { return site }}}}
	send := func() {
		t.Helper()
		if err := posts.SendDue(t.Context(), site); err != nil {
			t.Fatal(err)
		}
	}
	tea := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(tea, s.ada, s.mei)
	soon := fmt.Sprint(time.Now().Unix() + 3600)
	schedule := func(c *client, more ...string) string {
		t.Helper()
		return fmt.Sprint(c.zulip(200, "POST", "/scheduled_messages", form(append(more, "scheduled_delivery_timestamp", soon)...)).at("scheduled_message_id"))
	}
	due := func(ago int) {
		s.exec(fmt.Sprintf("UPDATE scheduled_messages SET send_at = %d WHERE failed IS NULL", time.Now().Unix()-int64(ago)))
	}
	said := func() int { return s.count("SELECT count(*) FROM messages WHERE sender_id = " + s.mei) }
	planned := func(c *client) int {
		return len(c.zulip(200, "GET", "/scheduled_messages", "").at("scheduled_messages").([]any))
	}

	// Scheduling saves no message, and others don't see it.
	before := said()
	id := schedule(mei, "type", "channel", "to", tea, "topic", "Plan", "content", "later\n\n")
	direct := schedule(mei, "type", "direct", "to", "["+noamID+"]", "content", "psst")
	equal(t, "messages", said(), before)
	equal(t, "of Mei", planned(mei), 2)
	equal(t, "of Ada", planned(ada), 0)
	for _, c := range []*client{ada, noam} {
		c.zulip(404, "PATCH", "/scheduled_messages/"+id, form("content", "mine"))
		c.zulip(404, "DELETE", "/scheduled_messages/"+id, "")
	}
	send()
	equal(t, "before the time", said(), before)

	// What can't be sent can't be scheduled either, or changed to.
	noam.zulip(400, "POST", "/scheduled_messages", form("type", "channel", "to", tea, "topic", "Plan", "content", "x", "scheduled_delivery_timestamp", soon))
	mei.zulip(400, "PATCH", "/scheduled_messages/"+id, form("content", " "))

	// Several servers look at once, and each message goes out once.
	due(5)
	var all sync.WaitGroup
	for range 4 {
		all.Go(send)
	}
	all.Wait()
	equal(t, "sent", said(), before+2)
	equal(t, "left", planned(mei), 0)
	equal(t, "text", s.one("SELECT content || ' ' || topic FROM messages WHERE sender_id = "+s.mei+" AND channel_id IS NOT NULL ORDER BY message_id DESC LIMIT 1"), "later Plan")
	mei.zulip(404, "DELETE", "/scheduled_messages/"+direct, "")

	// At once, by the app. Once, only one's own, and a refused one stays.
	hurry := "/whisperwell/1/scheduled/" + schedule(mei, "type", "channel", "to", tea, "topic", "Plan", "content", "now") + "/send"
	before = said()
	ada.want(404, "POST", hurry, "")
	s.exec("UPDATE subscriptions SET active = false WHERE user_id = " + s.mei + " AND channel_id = " + tea)
	mei.want(400, "POST", hurry, "")
	equal(t, "refused", said(), before)
	equal(t, "stays", planned(mei), 1)
	s.exec("UPDATE subscriptions SET active = true WHERE user_id = " + s.mei + " AND channel_id = " + tea)
	mei.want(204, "POST", hurry, "")
	mei.want(404, "POST", hurry, "")
	equal(t, "at once", said(), before+1)
	equal(t, "gone", planned(mei), 0)

	// Someone who lost access sends nothing and is told, and a later one still goes out.
	notices := func(person string) int {
		return s.count("SELECT count(*) FROM messages JOIN conversation_people USING (conversation_id) JOIN users u ON u.user_id = sender_id WHERE u.server_bot = 'notices' AND conversation_people.user_id = " + person + " AND content LIKE '%was not sent%'")
	}
	lost := schedule(mei, "type", "channel", "to", tea, "topic", "Plan", "content", "secret")
	schedule(mei, "type", "direct", "to", "["+noamID+"]", "content", "still")
	s.exec("UPDATE subscriptions SET active = false WHERE user_id = " + s.mei + " AND channel_id = " + tea)
	due(5)
	before = said()
	send()
	send()
	equal(t, "sent without access", said(), before+1)
	equal(t, "told", notices(s.mei), 1)
	equal(t, "others told", notices(s.ada)+notices(noamID), 0)
	equal(t, "failed", fmt.Sprint(mei.zulip(200, "GET", "/scheduled_messages", "").at("scheduled_messages").([]any)[0].(map[string]any)["failed"]), "true")
	// It needs another time, and a place that takes it.
	mei.refused("Scheduled delivery time must be in the future.", "PATCH", "/scheduled_messages/"+lost, form("content", "again"))
	mei.zulip(200, "PATCH", "/scheduled_messages/"+lost, form("type", "direct", "to", "["+noamID+"]", "scheduled_delivery_timestamp", soon))

	// Too late is not at all.
	due(11 * 60)
	before = said()
	send()
	equal(t, "too late", said(), before)
	equal(t, "told that", notices(s.mei), 2)

	// An account that is off sends nothing, and its bot says nothing.
	schedule(mei, "type", "direct", "to", "["+noamID+"]", "content", "gone")
	s.exec("UPDATE users SET active = false WHERE user_id = " + s.mei)
	due(5)
	send()
	equal(t, "of an account that is off", said(), before)
	equal(t, "told nothing", notices(s.mei), 2)
	s.exec("UPDATE users SET active = true WHERE user_id = " + s.mei)
	send()
	equal(t, "nor after it's on again", said(), before)

	// One that the server can't send doesn't hold up the others, and goes out when it can.
	s.exec("DELETE FROM scheduled_messages")
	s.exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.content = 'broken' THEN RAISE 'broken'; END IF; RETURN NEW; END $$`)
	schedule(ada, "type", "direct", "to", "["+noamID+"]", "content", "broken")
	schedule(ada, "type", "direct", "to", "["+noamID+"]", "content", "whole")
	s.exec("CREATE TRIGGER refuse BEFORE INSERT ON messages FOR EACH ROW EXECUTE FUNCTION refuse()")
	due(5)
	send()
	equal(t, "left behind", s.one("SELECT string_agg(content || coalesce(failed, ''), ' ') FROM scheduled_messages"), "broken")
	s.exec("DROP TRIGGER refuse ON messages")
	send()
	equal(t, "in the end", planned(ada), 0)
}

func TestReminders(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	const site = "https://chat.example.com"
	posts := &messages.Service{DB: s.db, People: &people.Service{DB: s.db, Auth: &auth.Service{DB: s.db, Origin: func(*http.Request) string { return site }}}}
	send := func() {
		t.Helper()
		if err := posts.SendDue(t.Context(), site); err != nil {
			t.Fatal(err)
		}
	}
	tea := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(tea, s.ada, s.mei)
	plan := ada.say(tea, "Plan", "```\nbiscuits\n```")
	psst := ada.tell(noamID, "psst")
	soon := fmt.Sprint(time.Now().Unix() + 3600)
	remind := func(c *client, message any, more ...string) string {
		t.Helper()
		return fmt.Sprint(c.zulip(200, "POST", "/reminders", form(append(more, "message_id", fmt.Sprint(message), "scheduled_delivery_timestamp", soon)...)).at("reminder_id"))
	}
	due := func() { s.exec("UPDATE reminders SET send_at = 1000") }
	heard := func(person string) []string {
		t.Helper()
		return strings.Split(s.one("SELECT coalesce(string_agg(content, '~' ORDER BY message_id), '') FROM messages JOIN conversation_people USING (conversation_id) JOIN users u ON u.user_id = sender_id WHERE u.server_bot = 'notices' AND conversation_people.user_id = "+person+" AND content LIKE '%reminded%'"), "~")
	}

	// Only of messages that someone may read, and only their own.
	mei.refused("Invalid message(s)", "POST", "/reminders", form("message_id", fmt.Sprint(psst), "scheduled_delivery_timestamp", soon))
	mei.refused("Maximum reminder note length: 1000 characters", "POST", "/reminders", form("message_id", fmt.Sprint(plan), "scheduled_delivery_timestamp", soon, "note", strings.Repeat("é", 1001)))
	mei.refused("Scheduled delivery time is too far in the future.", "POST", "/reminders", form("message_id", fmt.Sprint(plan), "scheduled_delivery_timestamp", "9000000000000"))
	first := remind(mei, plan, "note", "  buy milk\n")
	equal(t, "of others", fmt.Sprint(noam.zulip(200, "GET", "/reminders", "").at("reminders")), "[]")
	noam.zulip(404, "DELETE", "/reminders/"+first, "")
	send()
	equal(t, "before the time", heard(s.mei)[0], "")

	// It comes late rather than never, once, with the note and the message.
	due()
	var all sync.WaitGroup
	for range 4 {
		all.Go(send)
	}
	all.Wait()
	got := heard(s.mei)
	equal(t, "reminders", len(got), 1)
	for _, want := range []string{"from @_**Ada", fmt.Sprintf("/topic/Plan/near/%v)", plan), "Your note:\n```quote\n  buy milk\n```", "The message:\n````quote\n```\nbiscuits\n```\n````"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("no %q in %q", want, got[0])
		}
	}

	// Without access any more, it says nothing of the message, also in the list.
	remind(mei, plan, "note", "milk")
	s.exec("UPDATE subscriptions SET active = false WHERE user_id = " + s.mei + " AND channel_id = " + tea)
	if list := fmt.Sprint(mei.zulip(200, "GET", "/reminders", "").at("reminders")); strings.Contains(list, "biscuits") || strings.Contains(list, "Ada") {
		t.Error(list)
	}
	due()
	// An account that is off waits for it.
	s.exec("UPDATE users SET active = false WHERE user_id = " + s.mei)
	send()
	equal(t, "while it's off", len(heard(s.mei)), 1)
	s.exec("UPDATE users SET active = true WHERE user_id = " + s.mei)
	send()
	got = heard(s.mei)
	equal(t, "without access", got[len(got)-1], "You wanted to be reminded of a message that you can’t open any more.\n\nYour note:\n```quote\nmilk\n```")

	// A very long message leaves the quotation whole.
	long := ada.tell(noamID, strings.Repeat("x", 10000))
	remind(noam, long)
	due()
	send()
	if text := heard(noamID)[0]; len([]rune(text)) > 10000 || !strings.HasSuffix(text, "x\n[message truncated]\n```") {
		t.Errorf("%d characters, and the end is %q", len([]rune(text)), text[len(text)-40:])
	}
}
