package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	slackapi "github.com/occupysaas/whisperwell/api/slack"
	"github.com/occupysaas/whisperwell/internal/slack"
)

// slackClient calls Slack's methods as a program does.
type slackClient struct {
	*client
	key string
}

func (c slackClient) call(method string, pairs ...string) reply {
	c.site.t.Helper()
	old := c.header
	defer func() { c.header = old }()
	c.header = http.Header{"Authorization": {"Bearer " + c.key}}
	out := c.postRawTo(slack.Address+method, 200, "application/x-www-form-urlencoded", []byte(form(pairs...)))
	data, _ := json.Marshal(out.body)
	if err := slackapi.Fits(method, data); err != nil && method != "api.test" && out.at("error") != "unknown_method" {
		c.site.t.Errorf("%s: %v\n%s", method, err, data)
	}
	return out
}

func (c slackClient) ok(method string, pairs ...string) reply {
	c.site.t.Helper()
	out := c.call(method, pairs...)
	if out.at("ok") != true {
		c.site.t.Fatalf("%s %v: %v", method, pairs, out.body)
	}
	return out
}

func (c slackClient) fails(want, method string, pairs ...string) {
	c.site.t.Helper()
	if out := c.call(method, pairs...); out.at("ok") != false || out.at("error") != want {
		c.site.t.Errorf("%s %v: %v, want %s", method, pairs, out.body, want)
	}
}

func slackID(kind slack.Kind, number string) string {
	var n int64
	_, _ = fmt.Sscan(number, &n)
	return slack.ID(kind, n)
}

// eachOf is one field of each object in a list.
func eachOf(in any, field string) string {
	var all []string
	for _, one := range in.([]any) {
		all = append(all, fmt.Sprint(one.(map[string]any)[field]))
	}
	return strings.Join(all, " | ")
}

func newSlack(t *testing.T) (s *site, ada, mei *client, bot slackClient, botID string) {
	s, ada, mei, _, _ = newPeopleSite(t)
	made := mei.zulip(200, "POST", botsPath, form("short_name", "robo", "full_name", "Robo"))
	return s, ada, mei, slackClient{s.anonymous(), made.at("api_key").(string)}, fmt.Sprint(made.at("user_id"))
}

func TestSlackCalls(t *testing.T) {
	t.Parallel()
	s, _, mei, bot, botID := newSlack(t)
	me := bot.ok("auth.test")
	equal(t, "user", me.at("user_id"), slackID(slack.Person, botID))
	equal(t, "bot", me.at("bot_id"), slackID(slack.Bot, botID))
	bot.fails("unknown_method", "chat.postMessage2")
	bot.fails("invalid_arguments", "chat.postMessage", "text", "x")
	equal(t, "echo", fmt.Sprint(bot.ok("api.test", "a", "b").at("args")), "map[a:b]")
	bot.ok("team.info")
	slackClient{s.anonymous(), "x"}.fails("invalid_auth", "auth.test")

	// As JSON, with the key in the body, without one, and in the address, where it doesn't count.
	send := func(address, kind, body string) any {
		return s.anonymous().postRawTo(slack.Address+address, 200, kind, []byte(body)).at("error")
	}
	const asJSON, asForm = "application/json; charset=utf-8", "application/x-www-form-urlencoded"
	equal(t, "JSON", send("auth.test", asJSON, `{"token":"`+bot.key+`"}`), nil)
	equal(t, "form", send("auth.test", asForm, "token="+bot.key), nil)
	equal(t, "address", send("auth.test?token="+bot.key, asForm, ""), "not_authed")
	equal(t, "broken", send("auth.test", asJSON, `{"token`), "invalid_json")
	equal(t, "a list", send("auth.test", asJSON, `[]`), "json_not_object")
	equal(t, "null byte", send("auth.test", asJSON, `{"token":"a\u0000"}`), "invalid_charset")
	// Someone who is signed in to the web app isn't by that here.
	equal(t, "cookie", mei.postRawTo(slack.Address+"auth.test", 200, asForm, nil).at("error"), "not_authed")
	hook := mei.zulip(200, "POST", botsPath, form("short_name", "hook", "full_name", "Hook", "bot_type", "2")).at("api_key").(string)
	slackClient{s.anonymous(), hook}.fails("not_allowed_token_type", "auth.test")
	for name := range slackapi.Methods() {
		for _, one := range slack.Built() {
			if one == name {
				s.anonymous().want(200, "GET", slack.Address+name, "")
			}
		}
	}
	s.deactivate(botID)
	bot.fails("invalid_auth", "auth.test")
}

func TestSlackMessages(t *testing.T) {
	t.Parallel()
	s, ada, mei, bot, botID := newSlack(t)
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada, s.mei, botID)
	place := slackID(slack.Channel, open)
	last := func() string {
		return s.one(`SELECT concat_ws(' | ', nullif(topic, ''), content, client) FROM messages ORDER BY message_id DESC LIMIT 1`)
	}

	first := bot.ok("chat.postMessage", "channel", place, "text", "*Build* <https://example.com/1|one> by <@"+slackID(slack.Person, s.ada)+"> :tada:", "username", "x", "unfurl_links", "false")
	equal(t, "sent", last(), "**Build** [one](https://example.com/1) by @**Ada Bello|"+s.ada+"** :tada: | Slack API")
	equal(t, "warnings", fmt.Sprint(first.at("response_metadata", "warnings")), "[username has no effect on this server]")
	equal(t, "text", first.at("message", "text"), "*Build* <https://example.com/1|one> by <@"+slackID(slack.Person, s.ada)+"> :tada:")
	ts := first.at("ts").(string)

	// The first answer makes a topic, and the others follow, also after it was renamed.
	bot.ok("chat.postMessage", "channel", "#open", "text", "failed", "thread_ts", ts)
	day := s.one("SELECT to_char(sent_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') FROM messages ORDER BY message_id LIMIT 1")
	topic := s.one("SELECT topic FROM messages ORDER BY message_id DESC LIMIT 1")
	equal(t, "topic", topic, day+" Build one by @Ada Bello :tada:")
	answer := s.one("SELECT message_id::text FROM messages ORDER BY message_id DESC LIMIT 1")
	ada.zulip(200, "PATCH", "/messages/"+answer, form("topic", "Broken build", "propagate_mode", "change_all", "send_notification_to_new_thread", "false"))
	bot.ok("chat.postMessage", "channel", place, "text", "again", "thread_ts", ts)
	equal(t, "follows", last(), "Broken build | again | Slack API")
	mei.say(open, "Lunch", "Who is in?")
	ada.say(open, "lunch", "**I** am")

	all := bot.ok("conversations.history", "channel", place).at("messages")
	equal(t, "history", eachOf(all, "text"), "Who is in? | "+first.at("message", "text").(string))
	equal(t, "answers", eachOf(all, "reply_count"), "1 | 2")
	replies := bot.ok("conversations.replies", "channel", place, "ts", ts)
	equal(t, "replies", eachOf(replies.at("messages"), "text"), first.at("message", "text").(string)+" | failed | again")
	equal(t, "thread", eachOf(replies.at("messages"), "thread_ts"), ts+" | "+ts+" | "+ts)
	lunch := all.([]any)[0].(map[string]any)["ts"].(string)
	equal(t, "topic as thread", eachOf(bot.ok("conversations.replies", "channel", place, "ts", lunch).at("messages"), "text"), "Who is in? | *I* am")
	page := bot.ok("conversations.history", "channel", place, "limit", "1")
	equal(t, "more", page.at("has_more"), true)
	page = bot.ok("conversations.history", "channel", place, "limit", "1", "cursor", page.at("response_metadata", "next_cursor").(string))
	equal(t, "second page", eachOf(page.at("messages"), "ts"), ts)
	equal(t, "last page", page.at("response_metadata", "next_cursor"), "")
	equal(t, "newer", eachOf(bot.ok("conversations.history", "channel", place, "oldest", ts).at("messages"), "ts"), lunch)
	equal(t, "with", eachOf(bot.ok("conversations.history", "channel", place, "oldest", ts, "latest", ts, "inclusive", "true").at("messages"), "ts"), ts)
	bot.fails("invalid_ts_oldest", "conversations.history", "channel", place, "oldest", "x")
	bot.fails("thread_not_found", "conversations.replies", "channel", place, "ts", "1.000001")

	// Moving the topic into another one ends the thread, and the next answer begins a new one.
	ada.zulip(200, "PATCH", "/messages/"+answer, form("topic", "Lunch", "propagate_mode", "change_all", "send_notification_to_new_thread", "false"))
	bot.ok("chat.postMessage", "channel", place, "text", "new", "thread_ts", ts)
	equal(t, "new topic", s.one("SELECT topic FROM messages ORDER BY message_id DESC LIMIT 1"), topic)

	// Two first answers at once get one topic, and the same words another name.
	same := bot.ok("chat.postMessage", "channel", place, "text", "*Build* <https://example.com/1|one> by <@"+slackID(slack.Person, s.ada)+"> :tada:").at("ts").(string)
	var wait sync.WaitGroup
	for range 4 {
		wait.Go(func() {
			other := slackClient{s.anonymous(), bot.key}
			other.call("chat.postMessage", "channel", place, "text", "at once", "thread_ts", same)
		})
	}
	wait.Wait()
	equal(t, "one topic", s.one("SELECT string_agg(DISTINCT topic, ',') || count(*) FROM messages WHERE content LIKE '%at once'"), topic+" (2)4")

	// Changing and deleting.
	changed := bot.ok("chat.update", "channel", place, "ts", ts, "text", "fixed & done")
	equal(t, "changed", changed.at("text"), "fixed &amp; done")
	equal(t, "changed here", s.one("SELECT content FROM messages WHERE channel_id IS NOT NULL ORDER BY message_id LIMIT 1"), "fixed & done")
	bot.fails("cant_update_message", "chat.update", "channel", place, "ts", lunch, "text", "x")
	bot.fails("cant_delete_message", "chat.delete", "channel", place, "ts", lunch)
	bot.fails("message_not_found", "chat.update", "channel", place, "ts", "1.000001", "text", "x")
	link := bot.ok("chat.getPermalink", "channel", place, "message_ts", ts).at("permalink").(string)
	if !strings.HasSuffix(link, "/near/"+s.one("SELECT min(message_id)::text FROM messages WHERE channel_id IS NOT NULL")) {
		t.Error(link)
	}
	bot.ok("conversations.mark", "channel", place, "ts", ts)
	bot.ok("chat.delete", "channel", place, "ts", ts)
	equal(t, "thread is gone", s.count("SELECT count(*) FROM slack_threads"), 1)
	bot.ok("chat.meMessage", "channel", place, "text", "waves")
	equal(t, "me", last(), "/me waves | Slack API")

	bot.fails("no_text", "chat.postMessage", "channel", place)
	bot.fails("no_text", "chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[]}]`)
	bot.fails("invalid_blocks", "chat.postMessage", "channel", place, "blocks", `{`)
	bot.fails("msg_too_long", "chat.postMessage", "channel", place, "text", strings.Repeat("x", 40_001))
	before := s.count("SELECT count(*) FROM messages")
	bot.ok("chat.postMessage", "channel", place, "text", strings.Repeat("word ", 5_000))
	equal(t, "several", s.count("SELECT count(*) FROM messages")-before, 3)
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"section","text":{"type":"mrkdwn","text":"*a*"}},{"type":"actions","elements":[]}]`)
	equal(t, "blocks", last(), "**a** | Slack API")

	// Channels that have only topics, or none.
	ada.zulip(200, "PATCH", "/streams/"+open, form("topics_policy", "disable_empty_topic"))
	bot.ok("chat.postMessage", "channel", place, "text", "*Needs* one")
	equal(t, "named", last(), "Needs one | **Needs** one | Slack API")
	ada.zulip(200, "PATCH", "/streams/"+open, form("topics_policy", "allow_empty_topic"))
	only := s.newChannel(ada, "Only")
	s.putIn(only, botID)
	s.exec("UPDATE channels SET topics_policy = 'empty_topic_only' WHERE channel_id = $1", only)
	there := slackID(slack.Channel, only)
	plain := bot.ok("chat.postMessage", "channel", there, "text", "q").at("ts").(string)
	reply := bot.ok("chat.postMessage", "channel", there, "text", "a", "thread_ts", plain)
	if !strings.HasPrefix(s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"), "[↩](#narrow/channel/"+only+"/topic//near/") {
		t.Error(last())
	}
	equal(t, "without the link", reply.at("message", "text"), "a")

	// A channel that it isn't in, one it doesn't know, and one that is closed.
	hidden := s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	in := slackID(slack.Channel, hidden)
	ada.say(hidden, "t", "secret")
	for _, method := range []string{"chat.postMessage", "conversations.history", "conversations.info", "conversations.members", "conversations.join"} {
		bot.fails("channel_not_found", method, "channel", in, "text", "x")
	}
	bot.fails("channel_not_found", "chat.postMessage", "channel", "Hidden", "text", "x")
	ada.zulip(200, "DELETE", "/streams/"+only, "")
	bot.fails("is_archived", "chat.postMessage", "channel", there, "text", "x")
}

func TestSlackPlaces(t *testing.T) {
	t.Parallel()
	s, ada, mei, bot, botID := newSlack(t)
	s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	made := bot.ok("conversations.create", "name", "deploys")
	place := made.at("channel", "id").(string)
	bot.fails("name_taken", "conversations.create", "name", "Deploys")
	equal(t, "inside", made.at("channel", "is_member"), true)
	person := slackID(slack.Person, s.mei)
	bot.ok("conversations.invite", "channel", place, "users", person+","+slackID(slack.Person, s.ada))
	bot.fails("already_in_channel", "conversations.invite", "channel", place, "users", person)
	page := bot.ok("conversations.members", "channel", place, "limit", "2")
	rest := bot.ok("conversations.members", "channel", place, "limit", "2", "cursor", page.at("response_metadata", "next_cursor").(string))
	equal(t, "members", fmt.Sprint(len(page.at("members").([]any)), rest.at("members")), "2 ["+slackID(slack.Person, botID)+"]")
	equal(t, "count", bot.ok("conversations.info", "channel", place, "include_num_members", "true").at("channel", "num_members"), float64(3))
	bot.ok("conversations.setPurpose", "channel", place, "purpose", "All deploys")
	equal(t, "purpose", bot.ok("conversations.setTopic", "channel", place, "topic", "Deploys & more").at("channel", "purpose", "value"), "Deploys & more")
	bot.ok("conversations.rename", "channel", place, "name", "ships")
	bot.ok("conversations.kick", "channel", place, "user", person)
	bot.fails("not_in_channel", "conversations.kick", "channel", place, "user", person)
	bot.ok("conversations.leave", "channel", place)
	bot.ok("conversations.leave", "channel", place)
	bot.ok("conversations.join", "channel", place)
	bot.ok("conversations.archive", "channel", place)
	bot.fails("already_archived", "conversations.archive", "channel", place)
	equal(t, "archived", eachOf(bot.ok("conversations.list", "exclude_archived", "true").at("channels"), "name"), "general")
	bot.ok("conversations.unarchive", "channel", place)

	// Direct messages.
	direct := bot.ok("conversations.open", "users", person)
	chat := direct.at("channel", "id").(string)
	equal(t, "again", bot.ok("conversations.open", "users", person, "return_im", "true").at("already_open"), true)
	group := bot.ok("conversations.open", "users", person+","+slackID(slack.Person, s.ada)).at("channel", "id").(string)
	if chat[0] != 'D' || group[0] != 'G' {
		t.Error(chat, group)
	}
	ts := bot.ok("chat.postMessage", "channel", person, "text", "hello").at("ts").(string)
	answer := bot.ok("chat.postMessage", "channel", chat, "text", "there", "thread_ts", ts)
	equal(t, "no thread", answer.at("message", "thread_ts"), nil)
	bot.ok("chat.update", "channel", chat, "ts", answer.at("ts").(string), "text", "changed")
	if got := s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"); !strings.HasPrefix(got, "[↩](#narrow/dm/") || !strings.HasSuffix(got, ") changed") {
		t.Error(got)
	}
	equal(t, "direct", eachOf(bot.ok("conversations.history", "channel", chat).at("messages"), "text"), "changed | hello")
	equal(t, "one", eachOf(bot.ok("conversations.replies", "channel", chat, "ts", ts).at("messages"), "text"), "hello")
	bot.ok("conversations.close", "channel", chat)
	bot.ok("conversations.mark", "channel", chat, "ts", ts)

	types := []string{"types", "public_channel,private_channel,im,mpim", "limit", "1"}
	var found []string
	for cursor := ""; ; {
		page := bot.ok("conversations.list", append(types, "cursor", cursor)...)
		found = append(found, eachOf(page.at("channels"), "id"))
		if cursor = page.at("response_metadata", "next_cursor").(string); cursor == "" {
			break
		}
	}
	equal(t, "pages", strings.Join(found, " "), slackID(slack.Channel, "1")+" "+place+" "+chat+" "+group)
	equal(t, "mine", eachOf(bot.ok("users.conversations").at("channels"), "id"), place)
	bot.fails("invalid_types", "conversations.list", "types", "x")

	// Nobody else sees them.
	key := ada.want(200, "POST", "/api/v1/fetch_api_key?username=ada@example.com&password="+strings.ReplaceAll(password, " ", "%20"), "").at("api_key").(string)
	other := slackClient{s.anonymous(), key}
	other.fails("channel_not_found", "conversations.history", "channel", chat)
	other.ok("conversations.history", "channel", group)
	_ = mei
}

func TestSlackPeople(t *testing.T) {
	t.Parallel()
	s, _, mei, bot, botID := newSlack(t)
	person := slackID(slack.Person, s.mei)
	mei.zulip(200, "PATCH", "/settings", form("email_address_visibility", "1"))
	mei.zulip(200, "POST", "/users/me/status", form("status_text", "Tea", "emoji_name", "tea"))
	equal(t, "name", bot.ok("users.info", "user", person).at("user", "real_name"), "Mei Tanaka")
	bot.fails("user_not_found", "users.info", "user", "U000ZZZZZZ")
	equal(t, "email", bot.ok("users.lookupByEmail", "email", "mei@example.com").at("user", "id"), person)
	s.exec("UPDATE users SET email_visibility = 5 WHERE user_id = $1", s.mei)
	bot.fails("users_not_found", "users.lookupByEmail", "email", "mei@example.com")
	equal(t, "hidden", bot.ok("users.info", "user", person).at("user", "profile").(map[string]any)["email"], nil)
	equal(t, "status", bot.ok("users.profile.get", "user", person).at("profile", "status_text"), "Tea")
	bot.ok("users.getPresence", "user", person)
	bot.ok("users.setPresence", "presence", "auto")
	equal(t, "bot", bot.ok("bots.info", "bot", slackID(slack.Bot, botID)).at("bot", "name"), "Robo")
	bot.fails("bot_not_found", "bots.info", "bot", slackID(slack.Bot, s.mei))
	all := 0
	for cursor := ""; ; {
		page := bot.ok("users.list", "limit", "2", "cursor", cursor)
		all += len(page.at("members").([]any))
		if cursor = page.at("response_metadata", "next_cursor").(string); cursor == "" {
			break
		}
	}
	equal(t, "people", all, s.count("SELECT count(*) FROM users WHERE server_bot IS NULL"))
}
