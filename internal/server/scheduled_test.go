// Adapted from Zulip: zerver/tests/test_scheduled_messages.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP tests against PostgreSQL, and our own rules.

package server

import (
	"fmt"
	"net/http"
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
