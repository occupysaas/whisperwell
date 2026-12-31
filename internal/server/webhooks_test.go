package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const external = "/api/v1/external/"

func TestWebhooks(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	open := s.newChannel(ada, "Open")
	s.newChannel(ada, "Hidden", "invite_only", "true", "subscribers", "["+s.ada+"]")
	made := mei.zulip(200, "POST", botsPath, form("short_name", "hook", "full_name", "Hook", "bot_type", "2"))
	key := made.at("api_key").(string)
	tool := s.anonymous()
	address := func(name string, more ...string) string {
		return external + name + "?" + form(append([]string{"api_key", key}, more...)...)
	}
	last := func() string {
		return s.one(`SELECT concat_ws(' | ', coalesce((SELECT name FROM channels c WHERE c.channel_id = m.channel_id), 'direct'), topic, content, client) FROM messages m ORDER BY message_id DESC LIMIT 1`)
	}
	send := func(status int, address, kind, body string) reply {
		return tool.postRawTo(address, status, kind, []byte(body))
	}
	const asJSON, asForm = "application/json", "application/x-www-form-urlencoded"

	// By name, by number, to the owner, as a form, and as curl sends it.
	answer := send(200, address("slack_incoming", "stream", "open"), asJSON, `{"channel":"#deploys","text":"*Done*"}`)
	equal(t, "answer", fmt.Sprint(answer.body), "map[msg: ok:true result:success]")
	equal(t, "sent", last(), "Open | deploys | **Done** | ZulipSlackIncomingWebhook")
	send(200, address("slack_incoming", "stream", open, "topic", "mine"), asForm, "payload="+url.QueryEscape(`{"channel":"#deploys","text":"a; b"}`))
	equal(t, "sent", last(), "Open | mine | a; b | ZulipSlackIncomingWebhook")
	send(200, address("slack_incoming"), asForm, `{"text":"to me"}`)
	equal(t, "sent", last(), "direct | to me | ZulipSlackIncomingWebhook")
	before := s.count("SELECT count(*) FROM messages")
	send(200, address("slack_incoming", "stream", "open"), asJSON, `{"username":"Ada","icon_url":"https://example.com/a.png"}`)
	equal(t, "nothing to say", s.count("SELECT count(*) FROM messages"), before)

	// A long text is cut, and strange letters in a title don't stop it.
	send(200, address("slack_incoming", "stream", "open"), asJSON, `{"channel":"a\u0007b\u0000c","text":"\u0000`+strings.Repeat("x", 20_000)+`"}`)
	equal(t, "cut", s.one("SELECT concat(topic, ' ', char_length(content)) FROM messages ORDER BY message_id DESC LIMIT 1"), "abc 10000")
	send(413, address("slack_incoming", "stream", "open"), asJSON, `{"text":"`+strings.Repeat("x", 6<<20)+`"}`)

	// GitHub, from someone whose profile says who they are there.
	github := *tool
	github.header = tool.header.Clone()
	github.header.Set("X-GitHub-Event", "star")
	const star = `{"action":"created","sender":{"login":"mei-t","html_url":"https://github.com/mei-t"},"repository":{"name":"tools","full_name":"team/tools","html_url":"https://github.com/team/tools","private":true}}`
	event := func(status int, more ...string) reply {
		return github.postRawTo(address("github", append([]string{"stream", "open"}, more...)...), status, asJSON, []byte(star))
	}
	event(200)
	equal(t, "star", last(), "Open | tools | [mei-t](https://github.com/mei-t) starred the repository [team/tools](https://github.com/team/tools). | ZulipGitHubWebhook")
	field := fmt.Sprint(ada.zulip(200, "POST", "/realm/profile_fields", form("field_type", "7", "field_data", `{"subtype":"github"}`)).at("id"))
	mei.zulip(200, "PATCH", "/users/me/profile_data", form("data", `[{"id":`+field+`,"value":"Mei-T"}]`))
	event(200, "topic", "stars")
	equal(t, "star of someone here", last(), "Open | stars | [@_**"+s.one("SELECT display_name FROM users WHERE user_id = $1", s.mei)+"|"+s.mei+"**](https://github.com/mei-t) starred the repository [team/tools](https://github.com/team/tools). | ZulipGitHubWebhook")
	before = s.count("SELECT count(*) FROM messages")
	event(200, "ignore_private_repositories", "true")
	event(200, "only_events", `["push*"]`)
	equal(t, "left out", s.count("SELECT count(*) FROM messages"), before)
	equal(t, "wrong option", event(400, "ignore_private_repositories", "5").at("msg"), "ignore_private_repositories is not a boolean")
	github.header.Set("X-GitHub-Event", "something_new")
	equal(t, "new event", event(200).at("code"), "UNSUPPORTED_WEBHOOK_EVENT_TYPE")

	// The owner hears of a problem, but not of each one.
	warned := func(want string) {
		t.Helper()
		all := mei.notices()
		if got := all[len(all)-1]; !strings.Contains(got, want) {
			t.Errorf("the owner hears %q, want %q", got, want)
		}
		s.exec("UPDATE bot_warnings SET warned_at = now() - interval '61 minutes'")
	}
	send(200, address("slack_incoming", "stream", "gone [x]"), asJSON, `{"text":"x"}`)
	seen := len(mei.notices())
	send(200, address("slack_incoming", "stream", "gone too"), asJSON, `{"text":"x"}`)
	equal(t, "once an hour", len(mei.notices()), seen)
	warned("gone &#91;x&#93;")
	ada.zulip(200, "PATCH", "/streams/"+open, form("can_send_message_group", `{"new":{"direct_members":[`+s.ada+`],"direct_subgroups":[]}}`))
	equal(t, "closed", fmt.Sprint(send(400, address("slack_incoming", "stream", "Open"), asJSON, `{"text":"x"}`).body), "map[error:You do not have permission to post in this channel. ok:false]")
	warned("“Open”")
	before = s.count("SELECT count(*) FROM messages WHERE channel_id IS NOT NULL")
	send(200, address("slack_incoming", "stream", "Hidden"), asJSON, `{"text":"x"}`) // like one that isn't there
	equal(t, "hidden", s.count("SELECT count(*) FROM messages WHERE channel_id IS NOT NULL"), before)
	warned("“Hidden”")
	equal(t, "not JSON", send(400, address("slack_incoming"), asJSON, `x`).at("error"), "Malformed JSON")
	warned("Slack")
	equal(t, "no event", send(400, address("github"), asJSON, star).at("code"), "MISSING_HTTP_EVENT_HEADER")
	warned("GitHub")
	github.header.Set("X-GitHub-Event", "push")
	equal(t, "not GitHub's", github.postRawTo(address("github"), 400, asJSON, []byte(`{"a":1}`)).at("code"), "ANOMALOUS_WEBHOOK_PAYLOAD")
	warned("GitHub")

	// Only the key of a webhook bot works in an address.
	_, _ = mei.newBot("general")
	general := mei.zulip(200, "POST", botsPath, form("short_name", "other", "full_name", "Other")).at("api_key").(string)
	person := mei.want(200, "POST", "/api/v1/fetch_api_key?username=mei@example.com&password="+url.QueryEscape(password), "").at("api_key").(string)
	for _, wrong := range []string{general, person, "x", strings.Repeat("a", 32)} {
		equal(t, "wrong key", send(401, external+"slack_incoming?api_key="+wrong, asJSON, `{"text":"x"}`).at("code"), "INVALID_API_KEY")
	}
	equal(t, "no key", send(400, external+"github", asJSON, star).at("msg"), "Missing 'api_key' argument")
	tool.want(http.StatusMethodNotAllowed, "GET", address("github"), "")
	tool.want(404, "POST", address("gitlab"), "{}")
	mei.zulip(200, "DELETE", botsPath+"/"+fmt.Sprint(made.at("user_id")), "")
	send(401, address("slack_incoming"), asJSON, `{"text":"x"}`)
}
