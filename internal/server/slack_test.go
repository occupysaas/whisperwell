package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	slackapi "github.com/occupysaas/whisperwell/api/slack"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/people"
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
	bot.fails("invalid_blocks", "chat.postMessage", "channel", place, "blocks", `[{"type":"actions","elements":[]}]`)
	bot.fails("invalid_blocks", "chat.postMessage", "channel", place, "blocks", `{`)
	bot.fails("msg_too_long", "chat.postMessage", "channel", place, "text", strings.Repeat("x", 40_001))
	before := s.count("SELECT count(*) FROM messages")
	bot.ok("chat.postMessage", "channel", place, "text", strings.Repeat("word ", 5_000))
	equal(t, "several", s.count("SELECT count(*) FROM messages")-before, 3)
	bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"section","text":{"type":"mrkdwn","text":"*a*"}},{"type":"video"}]`)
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

func TestSlackFiles(t *testing.T) {
	t.Parallel()
	s, ada, mei, bot, botID := newSlack(t)
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada, botID)
	place := slackID(slack.Channel, open)
	upload := func(name, kind, body string) string {
		t.Helper()
		started := bot.ok("files.getUploadURLExternal", "filename", name, "length", fmt.Sprint(len(body)))
		address := strings.TrimPrefix(started.at("upload_url").(string), s.url)
		send := func() (int, string) {
			r, _ := http.NewRequest("POST", s.url+address, strings.NewReader(body))
			r.Header.Set("Content-Type", kind)
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			text, _ := io.ReadAll(res.Body)
			return res.StatusCode, string(text)
		}
		if status, text := send(); status != 200 || !strings.HasPrefix(text, "OK - ") {
			t.Fatal(status, text)
		}
		if status, _ := send(); status != 404 {
			t.Error("the address works twice", status)
		}
		return started.at("file_id").(string)
	}
	plan := upload("plan.txt", "application/octet-stream", "the plan")
	note := upload("note.txt", "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"other.txt\"\r\nContent-Type: text/plain\r\n\r\na note\r\n--x--\r\n")
	// In the order that the program wants, and not the one in which they came.
	done := bot.ok("files.completeUploadExternal", "files", `[{"id":"`+note+`"},{"id":"`+plan+`","title":"The [plan]"}]`, "channel_id", place, "initial_comment", "*Here*")
	equal(t, "files", eachOf(done.at("files"), "id"), note+" | "+plan)
	text := s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1")
	if !strings.HasPrefix(text, "**Here**\n[note.txt](/user_uploads/") || !strings.Contains(text, "/note.txt)\n[The ") {
		t.Error(text)
	}
	message := bot.ok("conversations.history", "channel", place).at("messages", 0)
	equal(t, "in the message", eachOf(message.(map[string]any)["files"], "name"), "note.txt | plan.txt")
	info := bot.ok("files.info", "file", plan).at("file").(map[string]any)
	equal(t, "where", fmt.Sprint(info["channels"], info["is_public"], info["size"]), "["+place+"] true 8")
	equal(t, "list", eachOf(bot.ok("files.list", "channel", place, "types", "all").at("files"), "id"), note+" | "+plan)
	equal(t, "page", fmt.Sprint(bot.ok("files.list", "count", "1", "page", "2").at("paging")), "map[count:1 page:2 pages:2 total:2]")
	equal(t, "after the last", fmt.Sprint(bot.ok("files.list", "count", "1", "page", "9").at("paging")), "map[count:1 page:9 pages:2 total:2]")
	equal(t, "no pictures", len(bot.ok("files.list", "types", "images").at("files").([]any)), 0)

	get := func(key, address string) (int, string) {
		r, _ := http.NewRequest("GET", address, nil)
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, strings.TrimSpace(string(body))
	}
	address := info["url_private"].(string)
	status, body := get(bot.key, address)
	equal(t, "download", fmt.Sprint(status, body), "200the plan")
	status, body = get("", address)
	equal(t, "without a key", fmt.Sprint(status, body), "401not_authed")

	// Someone else's bot doesn't see a file that is in no message, or in a hidden channel.
	_, other := ada.newBot("other")
	_, key, _ := (&http.Request{Header: other.header}).BasicAuth()
	stranger := slackClient{s.anonymous(), key}
	own := upload("own.txt", "text/plain", "mine")
	stranger.fails("file_not_found", "files.info", "file", own)
	stranger.fails("file_not_found", "files.completeUploadExternal", "files", `[{"id":"`+own+`"}]`, "channel_id", place)
	address = bot.ok("files.info", "file", own).at("file", "url_private").(string)
	status, _ = get(key, address)
	equal(t, "not theirs", status, 404)
	stranger.ok("files.info", "file", plan)
	stranger.fails("cant_delete_file", "files.delete", "file", plan)
	bot.ok("files.delete", "file", plan)
	bot.fails("file_not_found", "files.info", "file", plan)
	bot.fails("file_upload_size_restricted", "files.getUploadURLExternal", "filename", "x", "length", "99999999999")
	_ = mei
}

func TestSlackOthers(t *testing.T) {
	t.Parallel()
	s, ada, mei, bot, botID := newSlack(t)
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada, s.mei, botID)
	hidden := s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	ada.say(hidden, "t", "needle in secret")
	place := slackID(slack.Channel, open)
	ts := bot.ok("chat.postMessage", "channel", place, "text", "needle one").at("ts").(string)
	at := []string{"channel", place, "timestamp", ts}
	with := func(more ...string) []string { return append(append([]string{}, at...), more...) }

	bot.ok("reactions.add", with("name", "thumbsup")...)
	bot.fails("already_reacted", "reactions.add", with("name", "+1")...)
	bot.ok("reactions.add", with("name", "dog")...)
	bot.fails("invalid_name", "reactions.add", with("name", "no_such_thing")...)
	bot.fails("bad_timestamp", "reactions.add", "channel", place, "timestamp", "x", "name", "+1")
	equal(t, "names", eachOf(bot.ok("reactions.get", at...).at("message", "reactions"), "name"), "+1 | dog")
	equal(t, "list", len(bot.ok("reactions.list").at("items").([]any)), 1)
	bot.ok("reactions.remove", with("name", "+1")...)
	bot.fails("no_reaction", "reactions.remove", with("name", "+1")...)
	bot.fails("no_item_specified", "reactions.remove", "name", "+1")

	mei.say(open, "Topic", "another needle")
	found := bot.ok("search.messages", "query", "needle").at("messages")
	equal(t, "search", eachOf(found.(map[string]any)["matches"], "text"), "another needle | needle one")
	search := func(query string, more ...string) any {
		t.Helper()
		out := bot.ok("search.messages", append([]string{"query", query}, more...)...)
		return eachOf(out.at("messages", "matches"), "text")
	}
	equal(t, "from", search("needle from:<@"+slackID(slack.Person, s.mei)+">"), "another needle")
	equal(t, "from me", search("from:me in:#open"), "needle one")
	equal(t, "not", search(`needle -from:"Mei Tanaka"`), "needle one")
	equal(t, "nobody", search("needle from:nobody"), "")
	equal(t, "hidden", search("needle in:hidden"), "")
	equal(t, "pages", search("needle", "count", "1", "page", "2", "sort", "timestamp"), "needle one")
	equal(t, "oldest first", search("needle", "sort_dir", "asc"), "needle one | another needle")
	bot.fails("invalid_arguments", "search.messages", "query", "needle before:2027-01-01")

	group := mei.zulip(200, "POST", "/user_groups/create", form("name", "Ops Team", "description", "On call", "members", "["+s.mei+"]"))
	_ = group
	groups := bot.ok("usergroups.list", "include_users", "true", "include_count", "true").at("usergroups")
	equal(t, "groups", eachOf(groups, "handle")+eachOf(groups, "users"), "ops.team["+slackID(slack.Person, s.mei)+"]")
	id := groups.([]any)[0].(map[string]any)["id"].(string)
	equal(t, "in it", fmt.Sprint(bot.ok("usergroups.users.list", "usergroup", id).at("users")), "["+slackID(slack.Person, s.mei)+"]")
	bot.fails("no_such_subteam", "usergroups.users.list", "usergroup", "S000ZZZZZZ")
	bot.ok("emoji.list")

	later := fmt.Sprint(time.Now().Add(time.Hour).Unix())
	one := bot.ok("chat.scheduleMessage", "channel", place, "text", "*later*", "post_at", later)
	bot.ok("chat.scheduleMessage", "channel", place, "text", "answer", "post_at", later, "thread_ts", ts)
	bot.ok("chat.scheduleMessage", "channel", slackID(slack.Person, s.mei), "text", "direct", "post_at", later)
	bot.fails("time_in_past", "chat.scheduleMessage", "channel", place, "text", "x", "post_at", "5")
	bot.fails("invalid_time", "chat.scheduleMessage", "channel", place, "text", "x", "post_at", "soon")
	equal(t, "scheduled", eachOf(bot.ok("chat.scheduledMessages.list").at("scheduled_messages"), "text"), "*later* | answer | direct")
	equal(t, "in one channel", eachOf(bot.ok("chat.scheduledMessages.list", "channel", place, "limit", "1").at("scheduled_messages"), "text"), "*later*")
	if topic := s.one("SELECT topic FROM scheduled_messages WHERE content = 'answer'"); !strings.HasSuffix(topic, "needle one") {
		t.Error(topic)
	}
	bot.ok("chat.deleteScheduledMessage", "channel", place, "scheduled_message_id", one.at("scheduled_message_id").(string))
	bot.fails("invalid_scheduled_message_id", "chat.deleteScheduledMessage", "channel", place, "scheduled_message_id", one.at("scheduled_message_id").(string))

	// Everything that S2, S3 and S4 promise is there.
	for name, m := range slackapi.Methods() {
		if built := slices.Contains(slack.Built(), name); built != (m.Step == "S2" || m.Step == "S3" || m.Step == "S4" && name != "views.publish" && name != "chat.unfurl") {
			t.Errorf("%s is in %s: built is %v", name, m.Step, built)
		}
	}
	equal(t, "not yet", bot.ok("auth.revoke", "test", "1").at("revoked"), false)
	equal(t, "revoked", bot.ok("auth.revoke").at("revoked"), true)
	bot.fails("invalid_auth", "auth.test")
}

// What another model found when it read this.
func TestSlackCareful(t *testing.T) {
	t.Parallel()
	s, ada, mei, bot, botID := newSlack(t)
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada, s.mei, botID)
	place := slackID(slack.Channel, open)
	post := func(more ...string) string {
		t.Helper()
		return bot.ok("chat.postMessage", append([]string{"channel", place}, more...)...).at("ts").(string)
	}

	// A scheduled answer that is taken back leaves nothing, and a later one still says what it answers.
	first := post("text", "first")
	later := fmt.Sprint(time.Now().Add(time.Hour).Unix())
	plan := bot.ok("chat.scheduleMessage", "channel", place, "text", "planned", "post_at", later, "thread_ts", first)
	equal(t, "no thread yet", s.count("SELECT count(*) FROM slack_threads"), 0)
	bot.ok("chat.deleteScheduledMessage", "channel", place, "scheduled_message_id", plan.at("scheduled_message_id").(string))
	// Of two answers that wait, the first one begins the topic, wherever that is by then.
	bot.ok("chat.scheduleMessage", "channel", place, "text", "one", "post_at", later, "thread_ts", first)
	bot.ok("chat.scheduleMessage", "channel", place, "text", "two", "post_at", later, "thread_ts", first)
	accounts := &auth.Service{DB: s.db, Origin: func(*http.Request) string { return s.url }}
	posts := &messages.Service{DB: s.db, People: &people.Service{DB: s.db, Auth: accounts}}
	deliver := func() {
		t.Helper()
		s.exec("UPDATE scheduled_messages SET send_at = extract(epoch FROM now())::bigint - 1")
		if err := posts.SendDue(t.Context(), s.url); err != nil {
			t.Fatal(err)
		}
		equal(t, "all sent", s.count("SELECT count(*) FROM scheduled_messages"), 0)
	}
	deliver()
	thread := bot.ok("conversations.replies", "channel", place, "ts", first).at("messages")
	equal(t, "answers", eachOf(thread, "text"), "first | one | two")
	equal(t, "links", s.count("SELECT count(*) FROM messages WHERE content LIKE '[↩]%'"), 1)
	// The message may be gone by then.
	second := post("text", "second")
	bot.ok("chat.scheduleMessage", "channel", place, "text", "late", "post_at", later, "thread_ts", second)
	bot.ok("chat.delete", "channel", place, "ts", second)
	deliver()
	equal(t, "its own topic", s.count("SELECT count(*) FROM messages WHERE content = 'late' AND topic LIKE '%second'"), 1)

	// Only what is really too long is divided.
	before := s.count("SELECT count(*) FROM messages")
	post("text", strings.Repeat("x", 9900))
	equal(t, "one message", s.count("SELECT count(*) FROM messages"), before+1)

	// Pictures don't vanish without a word.
	sent := bot.ok("chat.postMessage", "channel", place, "blocks", `[{"type":"section","text":{"type":"mrkdwn","text":"Deploy?"},"accessory":{"type":"image","image_url":"https://example.com/a.png","alt_text":"a"}}]`)
	if got := fmt.Sprint(sent.at("response_metadata", "warnings")); !strings.Contains(got, "of the type image") {
		t.Error(got)
	}

	// Someone who came later, left and came back reads an answer without its question, and a
	// topic once.
	hidden := s.newChannel(ada, "Closed", "invite_only", "true", "history_public_to_subscribers", "false", "subscribers", "["+s.ada+"]")
	ada.say(hidden, "", "question")
	question := s.one("SELECT max(message_id) FROM messages")
	s.exec("INSERT INTO slack_threads (message_id, channel_id, topic) VALUES (" + question + ", " + hidden + ", 'answers')")
	s.putIn(hidden, botID)
	ada.say(hidden, "answers", "answer")
	ada.say(hidden, "A", "a1")
	out := form("subscriptions", `["Closed"]`, "principals", "["+botID+"]")
	ada.zulip(200, "DELETE", "/users/me/subscriptions", out)
	ada.say(hidden, "A", "unseen")
	s.putIn(hidden, botID)
	ada.say(hidden, "A", "a2")
	seen := bot.ok("conversations.history", "channel", slackID(slack.Channel, hidden)).at("messages").([]any)
	var texts []string
	for _, m := range seen {
		if m := m.(map[string]any); m["subtype"] == nil && m["user"] == slackID(slack.Person, s.ada) {
			texts = append(texts, fmt.Sprint(m["text"], " ", m["reply_count"]))
		}
	}
	equal(t, "history", strings.Join(texts, " | "), "a1 1 | answer <nil>")

	// A guest who may not begin conversations can't get nearer to someone by opening one.
	gusID := s.addUser("gus@example.com", "Gus Guest", auth.Guest)
	s.exec("UPDATE permissions SET direct_message_initiator_group = system_group('role:members')")
	key := "whisperwell_" + strings.Repeat("B", 52)
	s.exec("INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'app', sha256($2::text::bytea))", gusID, key)
	gus := slackClient{s.anonymous(), key}
	talks := s.count("SELECT count(*) FROM conversations")
	to := slackID(slack.Person, s.mei)
	gus.fails("restricted_action", "conversations.open", "users", to)
	gus.fails("restricted_action", "chat.postMessage", "channel", to, "text", "hi")
	equal(t, "conversations", s.count("SELECT count(*) FROM conversations"), talks)
	direct := bot.ok("conversations.open", "users", to).at("channel", "id").(string)
	if got := fmt.Sprint(bot.ok("conversations.close", "channel", direct).at("response_metadata", "warnings")); !strings.Contains(got, "stay open") {
		t.Error(got)
	}

	// The channel has to be the one where the message goes.
	plan = bot.ok("chat.scheduleMessage", "channel", direct, "text", "x", "post_at", later)
	planned := plan.at("scheduled_message_id").(string)
	bot.fails("invalid_scheduled_message_id", "chat.deleteScheduledMessage", "channel", place, "scheduled_message_id", planned)
	bot.ok("chat.deleteScheduledMessage", "channel", direct, "scheduled_message_id", planned)

	// Nor does a conversation with oneself stand for a channel.
	plan = bot.ok("chat.scheduleMessage", "channel", place, "text", "x", "post_at", later)
	planned = plan.at("scheduled_message_id").(string)
	self := bot.ok("conversations.open", "users", slackID(slack.Person, botID)).at("channel", "id").(string)
	bot.fails("invalid_scheduled_message_id", "chat.deleteScheduledMessage", "channel", self, "scheduled_message_id", planned)
	bot.ok("chat.deleteScheduledMessage", "channel", place, "scheduled_message_id", planned)

	// Another thread took the name that an answer would have had.
	twins := []string{post("text", "twin"), post("text", "twin")}
	bot.ok("chat.scheduleMessage", "channel", place, "text", "for the first", "post_at", later, "thread_ts", twins[0])
	post("text", "for the second", "thread_ts", twins[1])
	// Its text is changed in the app, which sends the channel and topic along.
	id, topic := s.one("SELECT scheduled_id::text FROM scheduled_messages"), s.one("SELECT topic FROM scheduled_messages")
	robo := s.withToken("robo-bot@whisperwell.invalid", bot.key)
	robo.zulip(200, "PATCH", "/scheduled_messages/"+id, form("type", "channel", "to", open, "topic", topic, "content", "changed"))
	equal(t, "still an answer", s.count("SELECT count(*) FROM scheduled_messages WHERE answers IS NOT NULL AND content = 'changed'"), 1)
	bot.ok("chat.delete", "channel", place, "ts", twins[0])
	deliver()
	equal(t, "apart", s.count("SELECT count(DISTINCT topic) FROM messages WHERE content = 'changed' OR content LIKE '%for the second'"), 2)

	bot.fails("invalid_cursor", "search.messages", "query", "x", "cursor", "next:4611686018427387904", "count", "2")
	equal(t, "not nobody", eachOf(bot.ok("search.messages", "query", `second -from:nobody -in:nowhere`).at("messages", "matches"), "text") != "", true)
	_ = mei
}
