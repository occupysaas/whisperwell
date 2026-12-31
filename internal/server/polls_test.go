package server

import (
	"fmt"
	"strings"
	"testing"
)

func pollForm(id, content string) string {
	return form("message_id", id, "msg_type", "widget", "content", content)
}

func TestPolls(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	channel := s.newChannel(ada, "Lunch", "invite_only", "true", "history_public_to_subscribers", "true")
	s.putIn(channel, s.ada)
	reg := ada.zulip(200, "POST", "/register", form("event_types", `["message","submessage"]`))
	queue, last := reg.at("queue_id").(string), number(reg.at("last_event_id"))
	id := ada.say(channel, "food", "/poll Where to?\n- Park\n- Lake\n- Park")

	const path = "/submessage"
	vote := func(key string, n int) string {
		return pollForm(id, fmt.Sprintf(`{"type":"vote","key":"%s","vote":%d}`, key, n))
	}
	option := func(text string, n int) string {
		return pollForm(id, fmt.Sprintf(`{"type":"new_option","option":"%s","idx":%d}`, text, n))
	}
	// Someone who can't read it can't vote either.
	mei.refused("Invalid message(s)", "POST", path, vote("canned,0", 1))
	s.putIn(channel, s.mei)
	mei.zulip(200, "POST", path, vote("canned,0", 1))
	mei.zulip(200, "POST", path, option("Beach", 1))
	mei.refused("You already added an option with this number.", "POST", path, option("Hill", 1))
	ada.zulip(200, "POST", path, option("Hill", 1))
	ada.zulip(200, "POST", path, vote(s.mei+",1", 1))
	for _, key := range []string{"canned,2", "canned,-1", "canned,00", "canned,", "9999,1", ""} {
		mei.refused("This poll doesn't have that option.", "POST", path, vote(key, 1))
	}
	mei.refused("This poll already has that option.", "POST", path, option("Lake", 2))
	mei.refused("This poll already has that option.", "POST", path, option("Hill", 2))
	mei.refused("You can't edit a question unless you are the author.", "POST", path, pollForm(id, `{"type":"question","question":"Mine?"}`))
	ada.zulip(200, "POST", path, pollForm(id, `{"type":"question","question":"Where?"}`))
	ada.zulip(200, "POST", path, pollForm(id, `{"type":"question","question":"Where now?"}`))

	// The message arrives as it was sent, and each change after it.
	events, _ := ada.nextEvents(queue, last)
	message := events[0].(map[string]any)["message"].(map[string]any)["submessages"].([]any)
	equal(t, "at first", len(message), 1)
	equal(t, "poll", message[0].(map[string]any)["content"], `{"widget_type": "poll", "extra_data": {"question": "Where to?", "options": ["Park", "Lake", "Park"]}}`)
	first := events[1].(map[string]any)
	equal(t, "type", first["type"], "submessage")
	equal(t, "voter", number(first["sender_id"]), s.mei)
	equal(t, "vote", first["content"], `{"type":"vote","key":"canned,0","vote":1}`)

	// Only the last change of each thing stays.
	for range 3 {
		mei.zulip(200, "POST", path, vote("canned,0", -1))
		mei.zulip(200, "POST", path, vote("canned,0", 1))
	}
	all := mei.zulip(200, "GET", "/messages/"+id, "").at("message", "submessages").([]any)
	var got []string
	for _, one := range all {
		got = append(got, one.(map[string]any)["content"].(string))
	}
	equal(t, "all", len(got), 6)
	equal(t, "question", strings.Contains(got[4], "Where now?"), true)
	equal(t, "last vote", got[5], `{"type":"vote","key":"canned,0","vote":1}`)

	// A poll stays as people answered it.
	ada.refused("Widgets cannot be edited.", "PATCH", "/messages/"+id, form("content", "/poll Else?"))
	// Another message doesn't become one.
	plain := ada.say(channel, "food", "Hello")
	ada.zulip(200, "PATCH", "/messages/"+plain, form("content", "/poll Late?"))
	ada.refused("You cannot attach a submessage to this message.", "POST", path, pollForm(plain, `{"type":"question","question":"Late?"}`))

	// Who leaves hears no more of it, and can't vote.
	reg = mei.zulip(200, "POST", "/register", form("event_types", `["submessage","subscription"]`))
	ada.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Lunch"]`, "principals", "["+s.mei+"]"))
	ada.zulip(200, "POST", path, vote("canned,0", 1))
	events, _ = mei.nextEvents(reg.at("queue_id").(string), number(reg.at("last_event_id")))
	for _, one := range events {
		equal(t, "after leaving", one.(map[string]any)["type"], "subscription")
	}
	mei.refused("Invalid message(s)", "POST", path, vote("canned,0", 1))

	// Deleting takes everything along.
	ada.zulip(200, "DELETE", "/messages/"+id, "")
	equal(t, "left", s.count("SELECT count(*) FROM submessages"), 0)
	mei.refused("Invalid message(s)", "POST", path, vote("canned,0", 1))
}

func TestPollLimits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	id := ada.tell(s.mei, "/poll")
	s.exec(`INSERT INTO submessages(message_id, sender_id, kind, key, content) SELECT $1, $2::bigint, 'new_option', $2::bigint || ',' || n, '{"option":"' || n || '"}' FROM generate_series(1, 199) n`, id, s.ada)
	content := `{"type":"new_option","option":"Tea","idx":%d}`
	mei.refused("A question or an option can have 1000 characters.", "POST", "/submessage", pollForm(id, `{"type":"new_option","option":"`+strings.Repeat("é", 1001)+`","idx":1}`))
	mei.zulip(200, "POST", "/submessage", pollForm(id, fmt.Sprintf(content, 1)))
	ada.refused("A poll can have 1001 options.", "POST", "/messages", form("type", "direct", "to", "["+s.mei+"]", "content", "/poll"+strings.Repeat("\na", 1002)))
	mei.refused("This poll has too many options.", "POST", "/submessage", pollForm(id, `{"type":"new_option","option":"Coffee","idx":2}`))
}
