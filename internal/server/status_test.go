package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestStatus(t *testing.T) {
	t.Parallel()
	s, ada, mei, guest, id := newPeopleSite(t)
	s.exec("UPDATE users SET role=600 WHERE user_id=$1", id)
	s.exec("UPDATE subscriptions SET active=false WHERE user_id=$1", id)
	const mine = "/users/me/status"
	path := "/users/" + s.mei + "/status"
	now := func(c *client) string { return fmt.Sprint(c.zulip(200, "GET", path, "").at("status")) }
	queue := fmt.Sprint(ada.zulip(200, "POST", "/register", form("event_types", `["user_status"]`)).at("queue_id"))

	equal(t, "none", now(ada), "map[]")
	mei.zulip(200, "POST", mine, form("status_text", " at lunch ", "emoji_name", "car"))
	all := "map[emoji_code:1f697 emoji_name:car reaction_type:unicode_emoji status_text:at lunch]"
	equal(t, "both", now(ada), all)
	equal(t, "state", fmt.Sprint(ada.zulip(200, "POST", "/register", "").at("user_status", s.mei)), all)
	mei.zulip(200, "POST", mine, form("emoji_name", ""))
	equal(t, "text only", now(ada), "map[status_text:at lunch]")
	mei.zulip(200, "POST", mine, form("away", "true"))
	equal(t, "away", now(ada), "map[away:true status_text:at lunch]")
	equal(t, "hides presence", mei.zulip(200, "POST", "/register", "").at("user_settings", "presence_enabled"), false)
	mei.zulip(200, "POST", mine, form("away", "false", "status_text", ""))
	equal(t, "cleared", now(ada), "map[]")
	equal(t, "rows", s.count("SELECT count(*) FROM user_statuses"), 0)

	mei.refused("Client did not pass any new values.", "POST", mine, "")
	mei.refused("status_text is too long (limit: 60 characters)", "POST", mine, form("status_text", strings.Repeat("é", 61)))
	mei.refused("status_text is not valid", "POST", mine, form("status_text", "a\x00b"))
	mei.refused("Emoji 'no_such_emoji' does not exist", "POST", mine, form("emoji_name", "no_such_emoji"))
	mei.refused("Invalid emoji name.", "POST", mine, form("emoji_name", "car", "emoji_code", "1f600"))
	mei.refused("Client must pass emoji_name if they pass either emoji_code or reaction_type.", "POST", mine, form("status_text", "x", "emoji_code", "1f697"))

	// Administrators can change it for others. Everyone can for themselves.
	ada.zulip(200, "POST", path, form("status_text", "back on Monday"))
	mei.zulip(200, "POST", path, form("emoji_name", "car"))
	equal(t, "for others", now(ada), "map[emoji_code:1f697 emoji_name:car reaction_type:unicode_emoji status_text:back on Monday]")
	mei.refused("Insufficient permission", "POST", "/users/"+s.ada+"/status", form("status_text", "no"))

	// Bots have none.
	s.exec("UPDATE users SET bot_type=1 WHERE user_id=$1", s.ada)
	ada.refused("This endpoint does not accept bot requests.", "POST", mine, form("status_text", "working"))
	ada.refused("No such user", "POST", "/users/"+s.ada+"/status", form("status_text", "working"))
	s.exec("UPDATE users SET bot_type=NULL WHERE user_id=$1", s.ada)

	// Guests see it of the people that they share something with.
	hidden := fmt.Sprint(guest.zulip(200, "POST", "/register", form("event_types", `["user_status","realm"]`)).at("queue_id"))
	mei.zulip(200, "POST", mine, form("emoji_name", "car"))
	s.exec("SELECT tell_everyone('realm','update',NULL,'presence_disabled')") // it marks the end
	some, _ := guest.nextEvents(hidden, "-1")
	equal(t, "a guest hears", fmt.Sprint(len(some), " ", some[0].(object)["type"]), "1 realm")
	guest.refused("No such user", "GET", path, "")
	equal(t, "hidden", len(guest.zulip(200, "POST", "/register", "").at("user_status").(object)), 0)
	s.putIn(s.newChannel(ada, "Shared"), s.mei, id)
	equal(t, "shared", now(guest), now(ada))

	var told []string
	for last := "-1"; len(told) < 7; {
		var some []any
		some, last = ada.nextEvents(queue, last)
		for _, e := range some {
			delete(e.(object), "id")
			delete(e.(object), "type")
			delete(e.(object), "user_id")
			told = append(told, strings.TrimPrefix(fmt.Sprint(e), "map"))
		}
	}
	equal(t, "events", strings.Join(told, " "), "[emoji_code:1f697 emoji_name:car reaction_type:unicode_emoji status_text:at lunch] [emoji_code: emoji_name: reaction_type:unicode_emoji] [away:true] [away:false status_text:] [status_text:back on Monday] [emoji_code:1f697 emoji_name:car reaction_type:unicode_emoji] [emoji_code:1f697 emoji_name:car reaction_type:unicode_emoji]")

	// It goes with the account's end, for others.
	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	ada.refused("User is deactivated", "GET", path, "")
	equal(t, "gone", len(ada.zulip(200, "POST", "/register", "").at("user_status").(object)), 0)
}
