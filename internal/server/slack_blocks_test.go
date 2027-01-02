package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/slack"
)

func TestSlackParts(t *testing.T) {
	t.Parallel()
	s, ada, _, bot, botID := newSlack(t)
	channel := s.newChannel(ada, "Releases", "subscribers", "["+s.ada+", "+botID+"]")
	place := slackID(slack.Channel, channel)
	blocks := `[{"type":"section","text":{"type":"mrkdwn","text":"*Deploy* 12?"}},
		{"type":"actions","block_id":"b","elements":[{"type":"button","action_id":"yes","value":"hush-hush","text":{"type":"plain_text","text":"Approve \u0000"}}]},
		{"type":"section","text":{"type":"mrkdwn","text":"Thanks"}}]`
	shown := func() (content, parts string) {
		id := s.one("SELECT max(message_id) FROM messages")
		m := ada.zulip(200, "GET", "/messages/"+id, "").at("message").(map[string]any)
		data, _ := json.Marshal(m["whisperwell_parts"])
		return m["content"].(string), string(data)
	}
	sent := bot.ok("chat.postMessage", "channel", place, "text", "for notifications", "blocks", blocks)
	ts := sent.at("ts").(string)
	content, parts := shown()
	if !strings.Contains(content, "<strong>Deploy</strong> 12?") || strings.Contains(content, "Approve") {
		t.Error(content)
	}
	want := `[{"html":"\u003cp\u003e\u003cstrong\u003eDeploy\u003c/strong\u003e 12?\u003c/p\u003e"},{"controls":[{"action":"yes","block":"b","kind":"button","text":"Approve \u0000"}]},{"html":"\u003cp\u003eThanks\u003c/p\u003e"}]`
	if parts != want {
		t.Errorf("got  %s\nwant %s", parts, want)
	}
	if warned := fmt.Sprint(sent.body); strings.Contains(warned, "warnings") {
		t.Error(warned)
	}
	equal(t, "value kept", s.count("SELECT count(*) FROM message_parts WHERE parts::text LIKE '%hush-hush%'"), 1)

	// A change replaces them, and one without blocks removes them.
	bot.ok("chat.update", "channel", place, "ts", ts, "blocks", strings.Replace(blocks, "Approve", "Yes", 1))
	if _, parts = shown(); !strings.Contains(parts, "Yes") || strings.Contains(parts, "Approve") {
		t.Error(parts)
	}
	bot.ok("chat.update", "channel", place, "ts", ts, "text", "Approved by Ada")
	if _, parts = shown(); parts != "null" {
		t.Error(parts)
	}
	equal(t, "gone", s.count("SELECT count(*) FROM message_parts"), 0)

	// Only buttons: their labels are the text. An answer keeps the link to what it answers.
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[{"type":"button","text":{"text":"A <b>"}},{"type":"button","text":{"text":"C"}}]}]`)
	if content, _ = shown(); content != "<p>A &lt;b&gt;, C</p>" {
		t.Error(content)
	}
	direct := slackID(slack.Person, s.ada)
	first := bot.ok("chat.postMessage", "channel", direct, "text", "question")
	bot.ok("chat.postMessage", "channel", first.at("channel").(string), "thread_ts", first.at("ts").(string), "blocks", blocks)
	content, parts = shown()
	if link := "near/"; !strings.Contains(content, link) || !strings.Contains(strings.SplitN(parts, "Deploy", 2)[0], link) {
		t.Errorf("no link: %s\n%s", content, parts)
	}

	// The parts go with their message, and what can't have them says so.
	later := fmt.Sprint(s.count("SELECT extract(epoch FROM now())::bigint + 600"))
	if out := bot.ok("chat.scheduleMessage", "channel", place, "post_at", later, "blocks", blocks); !strings.Contains(fmt.Sprint(out.body), "scheduled messages") {
		t.Error(out.body)
	}
	s.exec("DELETE FROM messages")
	equal(t, "gone with the messages", s.count("SELECT count(*) FROM message_parts"), 0)
	before := s.count("SELECT count(*) FROM messages")
	bot.fails("invalid_blocks", "chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[{"type":"button","text":{"text":"x"},"url":"javascript:alert(1)"}]}]`)
	long := strings.Repeat("x", 2900)
	section := `{"type":"section","text":{"type":"mrkdwn","text":"` + long + `"}},`
	bot.fails("msg_too_long", "chat.postMessage", "channel", place, "blocks", "["+strings.Repeat(section, 4)+`{"type":"actions","elements":[{"type":"button","text":{"text":"x"}}]}]`)
	equal(t, "nothing sent", s.count("SELECT count(*) FROM messages"), before)
}
