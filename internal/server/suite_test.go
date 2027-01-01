package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestIssueWebhooks(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	open := s.newChannel(ada, "Open")
	other := s.newChannel(ada, "Other")
	made := mei.zulip(200, "POST", botsPath, form("short_name", "hook", "full_name", "Hook", "bot_type", "2"))
	key := made.at("api_key").(string)
	tool := s.anonymous()
	count := func() int { return s.count("SELECT count(*) FROM messages") }
	last := func() string {
		return s.one(`SELECT concat_ws(' | ', c.name, topic, content, client) FROM messages m JOIN channels c USING (channel_id) ORDER BY message_id DESC LIMIT 1`)
	}
	deliver := func(status int, name, delivery, event, body string, more ...string) reply {
		at := external + name + "?" + form(append([]string{"api_key", key, "stream", "open"}, more...)...)
		tool.header.Set("X-Atlassian-Webhook-Identifier", delivery)
		return tool.postRawTo(at, status, "application/json", []byte(`{"webhookEvent":"`+event+`","user":{"accountId":"5b10","displayName":"Kim Park"},`+body+`}`))
	}
	issue := func(title string) string {
		return `"issue":{"key":"DEMO-1","self":"https://issues.example.com/rest/api/3/issue/7","fields":{"summary":"` + title + `"}}`
	}
	comment := func(text string) string {
		return issue("Slow") + `,"comment":{"author":{"accountId":"5b10","displayName":"Kim Park"},"body":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"` + text + `"}]}]}}`
	}
	changed := func(field string) string {
		return issue("Slow") + `,"changelog":{"items":[{"field":"` + field + `","fromString":"a","toString":"b"}]}`
	}
	const link = "[DEMO-1: Slow](https://issues.example.com/browse/DEMO-1)"

	deliver(200, "gidora", "d1", "jira:issue_created", issue("Slow"))
	equal(t, "created", last(), "Open | DEMO-1: Slow | Kim Park created "+link+". | WhisperwellGidoraWebhook")
	// The same delivery again.
	before := count()
	deliver(200, "gidora", "d1", "jira:issue_created", issue("Slow"))
	equal(t, "twice", count(), before)
	// A new title there doesn't start a new topic here.
	deliver(200, "gidora", "d2", "jira:issue_updated", issue("Very slow")+`,"changelog":{"items":[{"field":"summary","fromString":"Slow","toString":"Very slow"}]}`)
	if got := last(); !strings.HasPrefix(got, "Open | DEMO-1: Slow | Kim Park updated [DEMO-1: Very slow](") {
		t.Errorf("after a new title: %s", got)
	}
	// Nor does a new name or a resolved topic here.
	s.exec(`UPDATE messages SET topic = '✔ The slow page' WHERE channel_id = $1`, open)
	deliver(200, "gidora", "", "comment_created", comment("Hi"))
	equal(t, "resolved", last(), "Open | ✔ The slow page | Kim Park commented on "+link+"\n``` quote\nHi\n``` | WhisperwellGidoraWebhook")
	// Each channel has its own.
	deliver(200, "gidora", "d2", "comment_created", comment("Hi"), "stream", "Other")
	equal(t, "another channel", s.one(`SELECT topic FROM messages WHERE channel_id = $1 AND sender_id <> 0 ORDER BY message_id DESC LIMIT 1`, other), "DEMO-1: Slow")

	// What an address has to ask for, and what it can't have.
	before = count()
	for _, one := range [][2]string{{"jira:issue_updated", changed("labels")}, {"comment_updated", comment("Hi")}, {"comment_deleted", comment("Hi")}, {"project_updated", `"project":{}`}, {"attachment_created", issue("Slow")},
		{"comment_created", strings.Replace(comment("Hi"), `"comment":{`, `"comment":{"visibility":{"type":"role","value":"Administrators"},`, 1)},
		{"jira:issue_created", strings.Replace(issue("Slow"), `"fields":{`, `"fields":{"security":{"id":"1"},`, 1)}} {
		deliver(200, "gidora", "", one[0], one[1])
	}
	equal(t, "nothing said", count(), before)
	deliver(200, "gidora", "", "jira:issue_updated", changed("labels"), "only_events", `["jira:issue_*"]`)
	deliver(200, "gidora", "", "comment_updated", comment("Hi"), "only_events", `["comment_*"]`)
	deliver(200, "gidora", "", "gidora:test", `"webhook":{}`, "only_events", `["comment_*"]`)
	equal(t, "said", count(), before+3)
	equal(t, "test", last(), "Open | Gidora | Gidora can send messages here. | WhisperwellGidoraWebhook")
	// A chosen topic has all of it.
	deliver(200, "gidora", "", "comment_created", comment("Hi"), "topic", "Issues")
	if got := last(); !strings.HasPrefix(got, "Open | Issues | ") {
		t.Errorf("with a topic: %s", got)
	}

	deliver(200, "gidora", "d9", "comment_created", comment("Once"), "topic", "Issues")
	before = count()
	deliver(200, "gidora", "d9", "comment_created", comment("Once"), "topic", " Issues ")
	equal(t, "twice with a topic", count(), before)
	deliver(200, "gidora", "", "comment_created", comment("Hi"))
	if got := last(); !strings.HasPrefix(got, "Open | ✔ The slow page | ") {
		t.Errorf("after a chosen topic: %s", got)
	}
	deliver(200, "jira", "", "gidora:test", `"webhook":{}`)
	equal(t, "Gidora's test for Jira", count(), before+1)

	// Jira says more, and is known by other names.
	s.exec(`UPDATE users SET email = 'kim@example.com' WHERE user_id = $1`, s.mei)
	deliver(200, "jira", "", "comment_updated", strings.ReplaceAll(comment("Hi"), `"displayName"`, `"emailAddress":"Kim@example.com","displayName"`))
	if got := last(); !strings.Contains(got, " | @_**Mei Tanaka|"+s.mei+"** updated their comment on ") || !strings.HasSuffix(got, "ZulipJiraWebhook") {
		t.Errorf("jira: %s", got)
	}
	before = count()
	deliver(200, "jira", "", "sprint_started", `"sprint":{}`)
	equal(t, "silent", count(), before)
	deliver(200, "jira", "", "worklog_deleted", `"x":1`)
	deliver(400, "jira", "", "jira:issue_created", `"issue":{"key":5}`)
	got := tool.postRawTo(external+"jira?"+form("api_key", key), 400, "application/json", []byte(`{}`))
	equal(t, "not Jira's", fmt.Sprint(got.at("code"), " ", got.at("msg")), "ANOMALOUS_WEBHOOK_PAYLOAD Unable to parse request: Did Jira generate this event?")

	// When its message is gone, the topic has its first name again.
	s.exec("DELETE FROM messages WHERE channel_id = $1", open)
	deliver(200, "gidora", "", "comment_created", comment("Hi"))
	if got := last(); !strings.HasPrefix(got, "Open | DEMO-1: Slow | ") {
		t.Errorf("after deleting: %s", got)
	}
}
