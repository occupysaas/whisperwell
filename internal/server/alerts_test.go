package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func words(list ...string) string {
	return form("alert_words", `["`+strings.Join(list, `","`)+`"]`)
}

func TestAlertWords(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	mei, ada := s.signIn("mei@example.com"), s.signIn("ada@example.com")
	list := func(c *client) string {
		return fmt.Sprint(c.zulip(200, "GET", "/users/me/alert_words", "").at("alert_words"))
	}
	equal(t, "none", list(mei), "[]")
	reg := mei.zulip(200, "POST", "/register", form("event_types", `["alert_words"]`))
	equal(t, "state", fmt.Sprint(reg.at("alert_words")), "[]")
	equal(t, "answer", fmt.Sprint(mei.zulip(200, "POST", "/users/me/alert_words", words(" Lunch ", "", "deploy", "LUNCH")).at("alert_words")), "[Lunch deploy]")
	told, _ := mei.nextEvents(reg.at("queue_id").(string), "-1")
	equal(t, "event", fmt.Sprint(told[0].(object)["alert_words"]), "[Lunch deploy]")
	equal(t, "own", list(ada), "[]")
	equal(t, "removed", fmt.Sprint(mei.zulip(200, "DELETE", "/users/me/alert_words", words("DEPLOY", "other")).at("alert_words")), "[Lunch]")
	mei.refused("alert_words[0] is too long (limit: 100 characters)", "POST", "/users/me/alert_words", words(strings.Repeat("é", 101)))
	var many []string
	for i := range 100 {
		many = append(many, fmt.Sprint("word", i))
	}
	mei.refused("You can have at most 100 alert words.", "POST", "/users/me/alert_words", words(many...))
	equal(t, "as before", list(mei), "[Lunch]")
}

func TestAlertWordsInMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	channel := s.newChannel(ada, "Tea")
	s.putIn(channel, s.ada, s.mei)
	mei.zulip(200, "POST", "/users/me/alert_words", words("Lunch", "c++", "a.b", "昼食", "ÜBER"))
	flags := func(id string) string {
		m := mei.zulip(200, "GET", "/messages/"+id, "").at("message").(object)
		return fmt.Sprint(m["flags"])
	}
	for text, want := range map[string]bool{
		"Lunch?": true, "it is (lunch)": true, "say \"lunch\"": true, "**LUNCH**": true, "a\nlunch\nb": true, "lunch": true,
		"brunch": false, "lunches": false, "https://example.com/lunch": false, "pre-lunch": false,
		"We use C++.": true, "c+++": false, "a.b": true, "axb": false, "今日の昼食は": true, "über, all": true,
	} {
		id := ada.say(channel, "Plan", text)
		equal(t, text, strings.Contains(flags(id), "has_alert_word"), want)
	}
	other := s.newChannel(ada, "Away")
	s.putIn(other, s.ada)
	away := ada.say(other, "Plan", "lunch")
	equal(t, "not in the channel", s.one("SELECT count(*)::text FROM message_flags WHERE message_id = $1", away), "0")

	// An edit adds and takes away the mark. What a person set stays.
	id := ada.say(channel, "Edit", "nothing")
	mei.zulip(200, "POST", "/messages/flags", "messages=["+id+"]&op=add&flag=starred")
	ada.zulip(200, "PATCH", "/messages/"+id, form("content", "@**Mei Tanaka** lunch"))
	for _, flag := range []string{"starred", "mentioned", "has_alert_word"} {
		equal(t, flag, strings.Contains(flags(id), flag), true)
	}
	ada.zulip(200, "PATCH", "/messages/"+id, form("content", "nothing"))
	equal(t, "gone", flags(id), "[starred]")

	// Searching and live events know the mark. It isn't a mention.
	reg := func(narrow string) string {
		return mei.zulip(200, "POST", "/register", form("event_types", `["message"]`, "narrow", `[["is","`+narrow+`"]]`)).at("queue_id").(string)
	}
	alerted, mentioned := reg("alerted"), reg("mentioned")
	ada.say(channel, "Live", "nobody")
	last := ada.say(channel, "Live", "lunch")
	named := ada.say(channel, "Live", "@**Mei Tanaka**")
	told, _ := mei.nextEvents(alerted, "-1")
	equal(t, "live", number(told[0].(object)["message"].(object)["id"])+" "+fmt.Sprint(told[0].(object)["flags"]), last+" [has_alert_word]")
	told, _ = mei.nextEvents(mentioned, "-1")
	equal(t, "live mention", number(told[0].(object)["message"].(object)["id"]), named)
	found := mei.zulip(200, "GET", "/messages?"+form("anchor", "newest", "num_before", "100", "num_after", "0", "narrow", `[{"operator":"is","operand":"alerted"}]`), "").at("messages").([]any)
	if !slices.ContainsFunc(found, func(m any) bool { return number(m.(object)["id"]) == last }) || slices.ContainsFunc(found, func(m any) bool { return number(m.(object)["id"]) == named }) {
		t.Error("search", len(found))
	}
}

// TestMissedAfterEdit adds a mention to a message that nobody had an email about.
func TestMissedAfterEdit(t *testing.T) {
	t.Parallel()
	m := newMissing(t)
	id := m.say("Plan", "Hello")
	m.later()
	equal(t, "nothing for her", len(m.smtp.Messages()), 0)
	m.ada.zulip(200, "PATCH", "/messages/"+id, form("content", "Hello @**Mei Tanaka**"))
	m.later()
	equal(t, "one", len(m.smtp.Messages()), 1)
	m.ada.zulip(200, "PATCH", "/messages/"+id, form("content", "Hello again @**Mei Tanaka**"))
	m.later()
	equal(t, "not for the same mention", len(m.smtp.Messages()), 1)
}
