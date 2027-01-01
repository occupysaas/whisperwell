// Adapted from Zulip: zerver/tests/test_typing.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP tests against PostgreSQL, and our own rules.

package server

import (
	"fmt"
	"testing"
)

func TestTyping(t *testing.T) {
	s, ada, mei, noam, noamID := newPeopleSite(t)
	ch := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(ch, s.ada, s.mei)
	queue := func(c *client) func() string {
		r := c.zulip(200, "POST", "/register", form("event_types", `["typing","typing_edit_message"]`, "client_capabilities", `{"stream_typing_notifications":true}`))
		id, last := fmt.Sprint(r.at("queue_id")), fmt.Sprintf("%.0f", r.at("last_event_id"))
		return func() string {
			all, newest := c.nextEvents(id, last)
			last = newest
			out := ""
			for _, one := range all {
				e := one.(map[string]any)
				out += fmt.Sprintf("%v %v;", e["type"], e["op"])
			}
			return out
		}
	}
	adas, noams := queue(ada), queue(noam)
	there := func(op string) string { return form("op", op, "type", "channel", "stream_id", ch, "topic", "Plan") }
	m := mei.say(ch, "Plan", "hello")
	// Who isn't in the channel hears nothing, and can't say anything there.
	noam.zulip(400, "POST", "/typing", there("start"))
	mei.zulip(200, "POST", "/typing", there("start"))
	mei.zulip(200, "POST", "/messages/"+m+"/typing", form("op", "start"))
	noam.zulip(400, "POST", "/messages/"+m+"/typing", form("op", "start"))
	mei.zulip(200, "POST", "/typing", form("op", "stop", "to", "["+noamID+"]"))
	equal(t, "Ada hears", adas(), "typing start;typing_edit_message start;")
	equal(t, "Noam hears", noams(), "typing stop;")

	// Nor does someone who left before it was sent, even from a public channel.
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada, s.mei, noamID)
	public := mei.say(open, "Plan", "hello")
	mei.zulip(200, "POST", "/messages/"+public+"/typing", form("op", "start"))
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1::bigint AND user_id = $2::bigint", open, noamID)
	mei.zulip(200, "POST", "/typing", form("op", "start", "to", "["+noamID+"]"))
	equal(t, "Noam hears after leaving", noams(), "typing start;")
	equal(t, "Ada still hears it", adas(), "typing_edit_message start;")

	// Where a message can't go, nobody can be typing one.
	s.exec("UPDATE channels SET topics_policy = 'disable_empty_topic' WHERE channel_id = $1::bigint", ch)
	mei.refused("Sending messages to the general chat is not allowed in this channel.", "POST", "/typing", form("op", "start", "type", "channel", "stream_id", ch, "topic", ""))

	// Who doesn't want to hear it doesn't.
	ada.zulip(200, "PATCH", "/settings", form("receives_typing_notifications", "false"))
	mei.zulip(200, "POST", "/typing", there("start"))
	mei.zulip(200, "POST", "/messages/"+m+"/typing", form("op", "stop"))
	equal(t, "events for Ada", s.count("SELECT count(*) FROM events WHERE kind LIKE 'typing%' AND "+s.ada+" = ANY(people)"), 3)

	// Nor does anyone in a large channel, and the answer doesn't tell.
	s.exec("UPDATE users SET settings = settings - 'receives_typing_notifications'")
	s.exec("INSERT INTO users (email, display_name, password_hash) SELECT 'p' || n || '@example.com', 'P' || n, '' FROM generate_series(1, 99) n")
	s.exec("INSERT INTO subscriptions (user_id, channel_id, color) SELECT user_id, $1::bigint, '#000000' FROM users WHERE email LIKE 'p%@example.com' AND display_name LIKE 'P%' ON CONFLICT DO NOTHING", ch)
	before := s.count("SELECT count(*) FROM events WHERE kind LIKE 'typing%'")
	mei.zulip(200, "POST", "/typing", there("start"))
	mei.zulip(200, "POST", "/messages/"+m+"/typing", form("op", "start"))
	equal(t, "in a large channel", s.count("SELECT count(*) FROM events WHERE kind LIKE 'typing%'"), before)

	// The permission to write directly holds here too.
	s.exec("UPDATE permissions SET direct_message_permission_group = system_group('role:nobody')")
	mei.zulip(400, "POST", "/typing", form("op", "start", "to", "["+noamID+"]"))
}
