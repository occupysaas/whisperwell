// Adapted from Zulip: zerver/webhooks/slack_incoming/tests.py and zerver/webhooks/github/tests.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: made-up people and projects, and the questions are asked over HTTP.

package parity

import (
	"fmt"
	"strconv"
	"strings"
)

func init() {
	waits := []string{"create-bot", "get-bots", "create-channel", "get-messages"}
	// start makes a channel and a webhook bot, and returns what sends to it and reads the message.
	start := func(r *Run) (send func(tool, event, body string, v Values)) {
		r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/channels/create", Values: Values{"name": "Tools", "subscribers": "[{{Mei}}]"}, Waits: "create-channel"}).Name("channel", "id", "Tools")
		made := r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/bots", Values: Values{"short_name": "hook", "full_name": "Hook", "bot_type": "2"}, Waits: "create-bot"})
		made.Name("person", "user_id", "Hook")
		_, all := r.ask(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/bots", Waits: "get-bots"}) // another case has it
		made.Account("Hook", all, "bots[0].username")
		return func(tool, event, body string, v Values) {
			q := Request{Who: KeyInAddress("Hook"), Method: "POST", Path: "/api/v1/external/" + tool, Values: v, JSON: body}
			if event != "" {
				q.Header = map[string]string{"X-GitHub-Event": event}
			}
			r.Send(q)
		}
	}
	read := func(r *Run, about string, count int) {
		got := r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/messages", Waits: "get-messages", Only: []string{"messages"},
			Values: Values{"anchor": "newest", "num_before": strconv.Itoa(count), "num_after": "0", "apply_markdown": "false", "narrow": `[{"operator":"sender","operand":{{Hook}}}]`}})
		for i := range count {
			got.Name("message", fmt.Sprintf("messages[%d].id", i), fmt.Sprintf("%s %d", about, i+1))
		}
	}
	const repository = `"repository":{"name":"tools","full_name":"team/tools","html_url":"https://github.com/team/tools","private":true}`
	const kim = `"sender":{"login":"kim-park","html_url":"https://github.com/kim-park"}`
	event := func(more string) string { return "{" + more + "," + kim + "," + repository + "}" }
	const pull = `"number":7,"title":"Sort the list","html_url":"https://github.com/team/tools/pull/7","body":"It was *upside down*.","merged":true,"assignee":null,` +
		`"head":{"label":"kim-park:sort"},"base":{"label":"team:main"}`
	const issue = `"issue":{"number":8,"title":"It's slow!","html_url":"https://github.com/team/tools/issues/8","body":null}`
	const comment = `"comment":{"html_url":"https://github.com/team/tools/issues/8#c1","body":"Same here.\n` + "```\\nx\\n```" + `","commit_id":"0123456789abcdef"}`
	commits := func(n int) string {
		one := `{"id":"0123456789abcdef","url":"https://github.com/team/tools/commit/0","message":"Sort\n\nThe list.","author":{"name":"Noor Ali","username":"noor-ali"}}`
		return "[" + strings.TrimSuffix(strings.Repeat(one+",", n), ",") + "]"
	}
	push := func(more string) string {
		return event(`"ref":"refs/heads/main","compare":"https://github.com/team/tools/compare/a...b","created":false,` + more)
	}
	Cases = append(Cases,
		Case{Area: "webhooks", Name: "slack format", Shows: "Messages in the format of Slack's incoming webhooks, as many tools send them",
			From: []string{"slack_incoming/tests.py: SlackIncomingHookTests"}, Waits: waits,
			Run: func(r *Run) {
				send := start(r)
				to := Values{"stream": "Tools"}
				for _, body := range []string{
					`{"text":"Hello, *world*. <https://example.com|A link>, _slanted_ and ~gone~."}`,
					`{"channel":"#deploys","text":"Done","icon_emoji":":tada:","username":"Ada Bello"}`,
					`{"channel":"@kim","blocks":[{"type":"header","text":{"type":"plain_text","text":"Report"}},{"type":"divider"},{"type":"section","text":{"type":"mrkdwn","text":"*Three* things"},"fields":[{"type":"mrkdwn","text":"a|b"},{"type":"plain_text","text":"c\nd"},{"type":"mrkdwn","text":"e"}]},{"type":"context","elements":[{"type":"image","image_url":"https://example.com/a.png","alt_text":"A chart"},{"type":"mrkdwn","text":"Today"}]},{"type":"actions","elements":[]}]}`,
					`{"text":"left out","attachments":[{"title":"Load","title_link":"https://example.com/load","pretext":"Before","text":"High","fields":[{"title":"Host","value":"web-1"},{"title":"Only a title"},{"value":"Only a value"}],"image_url":"https://example.com/load.png","footer":"Monitor","ts":1700000000}]}`,
					`{"text":""}`,
				} {
					send("slack_incoming", "", body, to)
				}
				send("slack_incoming", "", `{"channel":"#deploys","text":"With a topic"}`, Values{"stream": "Tools", "topic": "Chosen"})
				send("slack_incoming", "", `{"text":"To the owner"}`, nil)
				read(r, "text", 6)
			}},
		Case{Area: "webhooks", Name: "github", Shows: "Events of GitHub, and which of them an address asks for",
			From: []string{"github/tests.py: GitHubWebhookTest"}, Waits: waits,
			Run: func(r *Run) {
				send := start(r)
				type sent struct{ event, body string }
				all := []sent{
					{"ping", event(`"zen":"Keep it simple."`)},
					{"push", push(`"deleted":false,"forced":false,"commits":` + commits(1))},
					{"push", push(`"deleted":false,"forced":true,"commits":` + commits(22))},
					{"push", push(`"deleted":true,"forced":false,"commits":[]`)},
					{"pull_request", event(`"action":"opened","pull_request":{` + pull + `}`)},
					{"pull_request", event(`"action":"closed","pull_request":{` + pull + `}`)},
					{"pull_request", event(`"action":"labeled","label":{"name":"bug"},"pull_request":{` + pull + `}`)},
					{"pull_request_review", event(`"action":"submitted","review":{"html_url":"https://github.com/team/tools/pull/7#r1","body":null,"state":"approved"},"pull_request":{` + pull + `}`)},
					{"issues", event(`"action":"opened",` + issue)},
					{"issues", event(`"action":"assigned","assignee":{"login":"noor-ali"},` + issue)},
					{"issue_comment", event(`"action":"created",` + issue + `,` + comment)},
					{"commit_comment", event(`"action":"created",` + comment)},
					{"release", event(`"action":"published","release":{"name":null,"tag_name":"v1.0","html_url":"https://github.com/team/tools/releases/1"}`)},
					{"check_run", event(`"action":"completed","check_run":{"name":"Tests","status":"completed","conclusion":"failure","head_sha":"0123456789abcdef","html_url":"https://github.com/team/tools/runs/1"}`)},
					{"star", event(`"action":"created"`)},
				}
				for _, one := range all {
					send("github", one.event, one.body, Values{"stream": "Tools"})
				}
				read(r, "event", 15)
				// Nothing comes of these.
				send("github", "check_suite", event(`"action":"completed"`), Values{"stream": "Tools"})
				send("github", "star", event(`"action":"created"`), Values{"stream": "Tools", "ignore_private_repositories": "true"})
				send("github", "push", all[1].body, Values{"stream": "Tools", "branches": "next, stable"})
				send("github", "push", all[1].body, Values{"stream": "Tools", "only_events": `["pull_request*"]`})
				send("github", "push", all[1].body, Values{"stream": "Tools", "exclude_events": `["push_*"]`})
				send("github", "something_new", event(`"action":"created"`), Values{"stream": "Tools"})
				// With a topic, the titles are in the text.
				chosen := Values{"stream": "Tools", "topic": "GitHub", "include_repository_name": "true", "include_emoji_indicators": "false"}
				send("github", "push", all[1].body, chosen)
				send("github", "issues", all[8].body, chosen)
				send("github", "pull_request", all[5].body, chosen)
				read(r, "with title", 3)
			}},
		Case{Area: "webhooks", Name: "jira", Shows: "Events of Jira: issues, changes and comments",
			From: []string{"jira/tests.py: JiraHookTests"}, Waits: waits,
			Run: func(r *Run) {
				send := start(r)
				const user = `"user":{"accountId":"5b10","displayName":"Kim Park"}`
				const author = `"author":{"accountId":"5b10","displayName":"Kim Park"}`
				issue := func(title, more string) string {
					return `"issue":{"id":"7","key":"DEMO-1","self":"https://issues.example.com/rest/api/2/issue/7","fields":{"summary":"` + title + `","priority":{"name":"High"}` + more + `}}`
				}
				event := func(name, more string) string { return `{"webhookEvent":"` + name + `",` + user + "," + more + "}" }
				changed := func(items string) string {
					return event("jira:issue_updated", issue("Slow page", `,"assignee":{"accountId":"5b11","displayName":"Noor Ali"}`)+`,"changelog":{"items":[`+items+`]}`)
				}
				comment := func(name, text string) string {
					return event(name, issue("Slow page", "")+`,"comment":{`+author+`,"body":"`+text+`"}`)
				}
				all := []string{
					event("jira:issue_created", issue("Slow page", `,"assignee":null`)),
					event("jira:issue_created", issue("Slow page", `,"assignee":{"accountId":"5b11","displayName":"Noor Ali"}`)),
					changed(`{"field":"status","fromString":"To Do","toString":"In Progress"}`),
					changed(`{"field":"assignee","fromString":null,"toString":"Noor Ali"},{"field":"labels","fromString":"","toString":"web"}`),
					comment("comment_created", `*Bold* {{code}} [a link|https://example.com/a] [https://example.com/b] [~nobody]\n{quote}said{quote}\n{code:go}x := 1{code}\n{noformat}y{noformat}\nbq. one line`),
					comment("comment_updated", `Better now\\!`),
					comment("comment_deleted", `Gone`),
					event("jira:issue_deleted", issue("Slow page", "")),
					`{"webhookEvent":"comment_created","comment":{"self":"https://issues.example.com/rest/api/2/issue/10000/comment/1",` + author + `,"body":"Old"}}`,
				}
				for _, body := range all {
					send("jira", "", body, Values{"stream": "Tools"})
				}
				send("jira", "", event("jira:issue_deleted", issue("Why?", "")), Values{"stream": "Tools", "topic": "Issues"})
				read(r, "event", len(all)+1)
				send("jira", "", event("worklog_created", `"worklog":{}`), Values{"stream": "Tools"})
				send("jira", "", event("something_new", `"x":1`), Values{"stream": "Tools"})
				send("jira", "", all[0], Values{"stream": "Tools", "only_events": `["comment_*"]`})
				send("jira", "", `{"x":1}`, Values{"stream": "Tools"})
			}},
		Case{Area: "webhooks", Name: "refused", Shows: "What a tool hears when its address or its request is wrong",
			From: []string{"test_webhooks_common.py: WebhooksCommonTestCase", "test_decorators.py: DecoratorTestCase.test_webhook_http_401"}, Waits: waits,
			Run: func(r *Run) {
				send := start(r)
				send("slack_incoming", "", `not JSON`, nil)
				send("slack_incoming", "", `{"text":"x"}`, Values{"stream": "Nowhere"})
				send("github", "", event(`"action":"created"`), nil)
				send("github", "star", `not JSON`, nil)
				send("github", "star", event(`"action":"created"`), Values{"stream": "Nowhere"})
				send("github", "star", event(`"action":"created"`), Values{"ignore_private_repositories": "perhaps"})
				r.Send(Request{Who: Anyone, Method: "POST", Path: "/api/v1/external/github", JSON: "{}"})
				r.Send(Request{Who: KeyInAddress("Hook"), Method: "GET", Path: "/api/v1/external/github"})
				r.Send(Request{Who: Anyone, Method: "POST", Path: "/api/v1/external/github", Values: Values{"api_key": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, JSON: "{}"})
				r.Send(Request{Who: KeyInAddress("Mei"), Method: "POST", Path: "/api/v1/external/slack_incoming", JSON: `{"text":"With a person's key"}`})
			}},
	)
}
