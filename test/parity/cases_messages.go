// Adapted from Zulip: zerver/tests/test_message_send.py,
// zerver/tests/test_message_fetch.py, zerver/tests/test_message_dict.py and
// zerver/tests/test_message_topics.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const messages = "/api/v1/messages"

func trySending(r *Run, who string, values Values) Answer {
	return r.Send(Request{Who: Key(who), Method: "POST", Path: messages, Values: values, Waits: "send-message"})
}

// post sends to a channel, and gives the message its text as a name.
func post(r *Run, who, channel, topic, text string) {
	trySending(r, who, Values{"type": "channel", "to": "{{" + channel + "}}", "topic": topic, "content": text}).Name("message", "id", text)
}

// write sends to people, who are names with commas between them.
func write(r *Run, who, people, text string) {
	to := "[{{" + strings.ReplaceAll(people, ",", "}},{{") + "}}]"
	trySending(r, who, Values{"type": "direct", "to": to, "content": text}).Name("message", "id", text)
}

func getMessages(r *Run, who, narrow string, more Values) {
	values := Values{"anchor": "newest", "num_before": "20", "num_after": "0", "narrow": narrow}
	maps.Copy(values, more)
	for name, value := range values {
		if value == "" {
			delete(values, name)
		}
	}
	r.Send(Request{Who: Key(who), Method: "GET", Path: messages, Values: values, Waits: "get-messages"})
}

func getTopics(r *Run, who, channel string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: people + "/me/" + place(channel) + "/topics", Values: values, Waits: "get-stream-topics"})
}

// getNotice reads the newest direct message to someone, which the server's bot wrote.
func getNotice(r *Run, who, name string) {
	values := Values{"anchor": "newest", "num_before": "1", "num_after": "0", "narrow": `[{"operator": "is", "operand": "dm"}]`, "apply_markdown": "false"}
	request := Request{Who: Key(who), Method: "GET", Path: messages, Values: values, Waits: "get-messages"}
	_, answer := r.ask(request)
	answer.Name("person", "messages[0].sender_id", "the server's bot")
	answer.Name("message", "messages[0].id", name)
	r.Send(request)
}

func getMessage(r *Run, who, message string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: messages + "/" + place(message), Values: values, Waits: "get-message"})
}

// becomesRead waits until a message is read. Zulip marks what someone left behind a
// little later.
func becomesRead(r *Run, who, message string) {
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		step, answer := r.ask(Request{Who: Key(who), Method: "GET", Path: messages + "/" + place(message), Waits: "get-message"})
		flags, _ := lookup(answer.body, "message.flags")
		if list, _ := flags.([]any); step.Status != 200 || slices.Contains(list, any("read")) {
			return
		}
		if time.Now().After(end) {
			r.fail("%s has %s still unread", who, message)
		}
	}
}

func in(channel string) string { return `{"operator": "channel", "operand": {{` + channel + `}}}` }

var messageCases = []Case{
	{
		Area: "messages", Name: "notices", Shows: "What people are told by message when someone puts them in a channel or takes them out",
		From: []string{"test_subs.py: StreamAdminTest.test_notification_multiple_channels_unsubscription", "test_subs.py: StreamAdminTest.test_no_notification_when_send_messages_disabled",
			"test_subs.py: SubscriptionAPITest.test_successful_subscriptions_notifies_pm"},
		Waits: []string{"create-channel", "subscribe", "unsubscribe", "get-messages", "get-user"},
		Run: func(r *Run) {
			for _, name := range []string{"Plan", "Team", "A*B"} {
				makeChannel(r, "Ada", name, Values{"subscribers": "[{{Ada}}]"})
			}
			others := Values{"principals": "[{{Ada}}, {{Mei}}, {{Noam}}]"}
			join(r, "Ada", `{"name": "Plan"}`, others)
			getNotice(r, "Mei", "to one")
			join(r, "Ada", `{"name": "Plan"}, {"name": "Team"}, {"name": "A*B"}`, others)
			getNotice(r, "Mei", "to two")
			join(r, "Ada", `{"name": "Team"}`, others) // nothing new
			leave(r, "Ada", `"Plan"`, others)
			getNotice(r, "Mei", "out of one")
			leave(r, "Ada", `"Team", "A*B"`, others)
			getNotice(r, "Mei", "out of two")
			leave(r, "Ada", `"Team"`, others)
			quiet := Values{"principals": "[{{Mei}}]", "send_new_subscription_messages": "false"}
			join(r, "Ada", `{"name": "Team"}`, quiet)
			leave(r, "Ada", `"Team"`, Values{"principals": "[{{Mei}}]", "send_messages_to_removed_subscribers": "false"})
			getNotice(r, "Mei", "out of two")
			r.Send(Request{Who: Key("Ada"), Method: "GET", Path: people + "/{the server's bot}", Waits: "get-user"})
		},
	},
	{
		Area: "messages", Name: "send and read", Shows: "A message to a channel, to one person, to several and to oneself, and what it looks like",
		From: []string{"test_message_send.py: MessagePOSTTest.test_long_topic", "test_message_send.py: PersonalMessageSendTest.test_group_direct_message",
			"test_message_dict.py: TestMessageForIdsDisplayRecipientFetching", "test_message_topics.py: EmptyTopicNameTest"},
		Waits: []string{"create-channel", "send-message", "get-message", "get-messages", "get-stream-topics"},
		Run: func(r *Run) {
			makeChannel(r, "Mei", "Tea & cake", Values{"subscribers": "[{{Mei}}, {{Gus}}]"})
			post(r, "Mei", "Tea & cake", " Lunch [1] ", "plain")
			getMessage(r, "Mei", "plain", nil)
			getMessage(r, "Noam", "plain", nil)
			getMessage(r, "Mei", "plain", Values{"apply_markdown": "false"})
			post(r, "Gus", "Tea & cake", "", "no topic")
			getMessage(r, "Mei", "no topic", nil)
			getMessage(r, "Mei", "no topic", Values{"allow_empty_topic_name": "true"})
			trySending(r, "Mei", Values{"type": "stream", "to": "tea & CAKE", "topic": "(no topic)", "content": "old"}).Name("message", "id", "old")
			trySending(r, "Mei", Values{"type": "stream", "to": `["Tea & cake"]`, "topic": "general chat", "content": "older"}).Name("message", "id", "older")
			trySending(r, "Mei", Values{"type": "channel", "to": "Tea & cake", "topic": strings.Repeat("é", 61), "content": "\n long topic \n"}).Name("message", "id", "long")
			getMessage(r, "Mei", "long", nil)
			post(r, "Mei", "Tea & cake", "lunch [1]", "again")
			write(r, "Mei", "Noam", "direct")
			getMessage(r, "Noam", "direct", nil)
			write(r, "Mei", "Noam,Gus,Mei", "to three")
			getMessage(r, "Gus", "to three", nil)
			write(r, "Mei", "Mei", "a note")
			getMessage(r, "Mei", "a note", nil)
			for _, narrow := range []string{in("Tea & cake"), in("Tea & cake") + `, {"operator": "topic", "operand": "LUNCH [1]"}`, in("Tea & cake") + `, {"operator": "topic", "operand": "general chat"}`} {
				getMessages(r, "Mei", "["+narrow+"]", nil)
				getMessages(r, "Noam", "["+narrow+"]", Values{"client_gravatar": "false", "apply_markdown": "false", "allow_empty_topic_name": "true"})
			}
			getTopics(r, "Mei", "Tea & cake", nil)
			getTopics(r, "Noam", "Tea & cake", Values{"allow_empty_topic_name": "true"})
			getTopics(r, "Mei", "999999999", nil)
		},
	},
	{
		Area: "messages", Name: "send wrongly", Shows: "Messages that can't be sent",
		From:  []string{"test_message_send.py: MessagePOSTTest", "test_message_send.py: ExtractTest", "test_message_send.py: SendToStrTest"},
		Waits: []string{"create-channel", "send-message", "archive-stream"},
		Run: func(r *Run) {
			makeChannel(r, "Mei", "Public", Values{"subscribers": "[{{Mei}}]"})
			makeChannel(r, "Mei", "Old", Values{"subscribers": "[{{Mei}}]"})
			archiveChannel(r, "Ada", "Old")
			for _, wrong := range []Values{
				{"content": " \n"}, {"content": "a\x00b"}, {"topic": "a\nb"}, {"topic": "<none>"}, {"to": "999999999"}, {"to": "Nowhere"}, {"to": `["Public", "Old"]`},
				{"to": `[1.5]`}, {"to": "Old"}, {"to": "[]"}, {"type": "letter"}, {"to": "<none>"}, {"content": "<none>"}, {"sender": "ada@example.com"},
				{"type": "direct", "to": "[]"}, {"type": "direct", "to": "[999999999]"}, {"type": "direct", "to": "nobody@example.com"},
				{"type": "direct", "to": `[{{Noam}}, "gus@example.com"]`}, {"type": "direct", "to": `["gus@example.com", {{Noam}}]`}, {"type": "direct", "to": `[{{Dora}}]`},
				{"type": "direct", "to": `[1.5]`}, {"type": "direct", "to": `{"a": 1}`}, {"type": "direct", "to": " , "},
			} {
				values := Values{"type": "channel", "to": "Public", "topic": "Plan", "content": "x"}
				maps.Copy(values, wrong)
				for name, value := range values {
					if value == "<none>" {
						delete(values, name)
					}
				}
				trySending(r, "Mei", values)
			}
		},
	},
	{
		Area: "messages", Name: "who may send", Shows: "Each kind of person, to each kind of channel",
		From: []string{"test_message_send.py: MessagePOSTTest.test_can_send_message_group_permission", "test_message_send.py: MessagePOSTTest.test_can_create_topic_group_permission",
			"test_message_send.py: CheckMessageTest.test_guest_user_can_send_message", "test_message_send.py: CheckMessageTest.test_message_send_in_channel_with_topics_disabled"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "send-message", "get-stream-topics"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", nil)
			makeChannel(r, "Ada", "Shared", Values{"invite_only": "true", "history_public_to_subscribers": "true", "can_subscribe_group": only("Noam"), "subscribers": "[{{Mei}}, {{Gus}}]"})
			makeChannel(r, "Ada", "Protected", Values{"invite_only": "true", "can_subscribe_group": only("Noam"), "subscribers": "[{{Mei}}, {{Gus}}]"})
			makeChannel(r, "Ada", "News", Values{"can_send_message_group": only("Mei"), "subscribers": "[{{Gus}}]"})
			makeChannel(r, "Ada", "Fixed", Values{"can_create_topic_group": only("Mei")})
			makeChannel(r, "Ada", "Named", Values{"topics_policy": `"disable_empty_topic"`})
			makeChannel(r, "Ada", "Unnamed", Values{"topics_policy": `"empty_topic_only"`})
			n := 0
			for _, channel := range []string{"Public", "Shared", "Protected", "News", "Fixed", "Named", "Unnamed"} {
				for _, who := range []string{"Ines", "Mei", "Noam", "Gus"} {
					for _, topic := range []string{"Plan", ""} {
						n++
						values := Values{"type": "channel", "to": "{{" + channel + "}}", "topic": topic, "content": "x"}
						_, answer := r.ask(Request{Who: Key(who), Method: "POST", Path: messages, Values: values, Waits: "send-message"})
						body, _ := answer.body.(map[string]any)
						if body["result"] == "success" {
							answer.Name("message", "id", fmt.Sprint("message ", n))
							continue
						}
						trySending(r, who, values)
					}
				}
			}
			getTopics(r, "Mei", "Fixed", nil)
		},
	},
	{
		Area: "messages", Name: "search", Shows: "Words in topics and messages, links, mentions and matching by number",
		From:  []string{"test_message_fetch.py: GetOldMessagesTest"},
		Waits: []string{"create-channel", "send-message", "get-messages", "check-messages-match-narrow"},
		Run: func(r *Run) {
			makeChannel(r, "Mei", "Public", Values{"subscribers": "[{{Mei}},{{Noam}}]"})
			post(r, "Mei", "Public", "Plans & dates", "deploy today")
			post(r, "Mei", "Public", "News", "[photo](https://example.com/photo.png) @**|{{Noam}}**")
			for _, term := range []string{
				`["search","deploy"]`, `["search","plans"]`, `["search","deployed"]`, `["search","\"deploy today\""]`,
				`{"operator":"search","operand":"deploy","negated":true}`, `["has","link"]`, `["has","image"]`, `["is","alerted"]`, `{"operator":"mentions","operand":{{Noam}}}`,
			} {
				getMessages(r, "Mei", "["+in("Public")+","+term+"]", nil)
			}
			for _, narrow := range []string{`[["search","deploy"]]`, `[["topic","Plans & dates"]]`} {
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: messages + "/matches_narrow", Values: Values{"msg_ids": "[{{deploy today}},999999999]", "narrow": narrow}, Waits: "check-messages-match-narrow"})
			}
		},
	},
	{
		Area: "messages", Name: "ranges", Shows: "Parts of a list before, after and around a message, by number and by date",
		From:  []string{"test_message_fetch.py: GetOldMessagesTest", "test_message_fetch.py: PostProcessTest"},
		Waits: []string{"create-channel", "send-message", "get-messages"},
		Run: func(r *Run) {
			makeChannel(r, "Mei", "Public", Values{"subscribers": "[{{Mei}}]"})
			for i := range 5 {
				post(r, "Mei", "Public", "Plan", fmt.Sprint("m", i+1))
			}
			ask := func(anchor, before, after string, more Values) {
				values := Values{"anchor": anchor, "num_before": before, "num_after": after}
				maps.Copy(values, more)
				getMessages(r, "Mei", "["+in("Public")+"]", values)
			}
			for _, anchor := range []string{"{{m1}}", "{{m3}}", "{{m5}}", "0", "oldest", "newest", "-1", "99999999999999999999"} {
				for _, size := range [][2]string{{"0", "0"}, {"1", "0"}, {"0", "1"}, {"1", "1"}, {"5", "5"}} {
					ask(anchor, size[0], size[1], nil)
				}
			}
			ask("{{m3}}", "2", "0", Values{"include_anchor": "false"})
			ask("{{m3}}", "0", "2", Values{"include_anchor": "false"})
			ask("{{m3}}", "1", "1", Values{"include_anchor": "false"})
			ask("first", "1", "1", nil)
			ask("", "1", "1", nil)
			ask("newest", "5001", "0", nil)
			ask("newest", "-1", "0", nil)
			ask("newest", "x", "0", nil)
			ask("date", "1", "1", nil)
			ask("date", "1", "1", Values{"anchor_date": "2001-02-03"})
			ask("date", "1", "1", Values{"anchor_date": "2001-02-03T04:05:06Z"})
			ask("date", "2", "1", Values{"anchor_date": "2101-02-03T04:05:06+01:00"})
			ask("date", "1", "1", Values{"anchor_date": "yesterday"})
			none := Values{"anchor": "", "num_before": "", "num_after": ""}
			with := func(more Values) Values { all := maps.Clone(none); maps.Copy(all, more); return all }
			getMessages(r, "Mei", "", with(Values{"message_ids": "[{{m4}}, {{m2}}, 999999999]"}))
			getMessages(r, "Noam", "", with(Values{"message_ids": "[{{m4}}, {{m2}}]"}))
			getMessages(r, "Noam", "["+in("Public")+"]", with(Values{"message_ids": "[{{m4}}, {{m2}}]"}))
			getMessages(r, "Mei", "", with(Values{"message_ids": "[]"}))
			getMessages(r, "Mei", "", Values{"message_ids": "[{{m4}}]"})
		},
	},
	{
		Area: "messages", Name: "filters", Shows: "Filters for places and people, alone, together and turned around",
		From:  []string{"test_message_fetch.py: NarrowBuilderTest", "test_message_fetch.py: IncludeHistoryTest.test_ok_to_include_history", "test_message_fetch.py: GetOldMessagesTest"},
		Waits: []string{"create-channel", "send-message", "get-messages"},
		Run: func(r *Run) {
			makeChannel(r, "Mei", "Public", Values{"subscribers": "[{{Mei}}, {{Noam}}]"})
			makeChannel(r, "Mei", "Other", Values{"subscribers": "[{{Mei}}]"})
			post(r, "Mei", "Public", "Plan", "one")
			post(r, "Noam", "Public", "plan", "two")
			post(r, "Mei", "Public", "✔ Lunch", "three")
			post(r, "Mei", "Other", "Plan", "four")
			write(r, "Mei", "Noam", "five")
			write(r, "Noam", "Mei,Gus", "six")
			write(r, "Mei", "Mei", "seven")
			// Both servers also have messages of their own, so every list is of these people.
			for _, narrow := range []string{
				`["channel", "public"], ["topic", "PLAN"]`, `["stream", "Public"]`, in("Other"), in("Public") + ", " + in("Other"),
				in("Public") + `, {"operator": "sender", "operand": {{Mei}}, "negated": true}`, in("Public") + `, {"operator": "topic", "operand": "plan", "negated": true}`,
				in("Public") + `, ["is", "resolved"]`, in("Public") + `, {"operator": "is", "operand": "resolved", "negated": true}`,
				`["sender", "mei@example.com"]`, `{"operator": "sender", "operand": {{Mei}}}`, `{"operator": "sender", "operand": {{Mei}}}, {"operator": "channel", "operand": {{Public}}, "negated": true}`,
				`{"operator": "sender", "operand": {{Mei}}}, ["channels", "public"]`, `{"operator": "sender", "operand": {{Mei}}}, {"operator": "channels", "operand": "public", "negated": true}`,
				`{"operator": "sender", "operand": {{Mei}}}, ["is", "dm"]`, `{"operator": "sender", "operand": {{Mei}}}, {"operator": "is", "operand": "private", "negated": true}`,
				`{"operator": "dm", "operand": [{{Noam}}]}`, `{"operator": "dm", "operand": [{{Mei}}]}`, `{"operator": "dm", "operand": [{{Noam}}, {{Gus}}]}`, `{"operator": "dm", "operand": [{{Ada}}]}`, `{"operator": "dm", "operand": []}`,
				`["pm-with", "noam@example.com"]`, `["pm-with", "nobody@example.com"]`, `{"operator": "sender", "operand": {{Mei}}}, {"operator": "dm", "operand": [{{Noam}}], "negated": true}`,
				`{"operator": "dm-including", "operand": {{Noam}}}`, `{"operator": "sender", "operand": {{Mei}}}, {"operator": "dm-including", "operand": {{Mei}}}`, `{"operator": "dm-including", "operand": 999999999}`,
				`["id", "{{two}}"]`, `["id", "x"]`, `["near", "{{one}}"], {"operator": "sender", "operand": {{Noam}}}`,
				`{"operator": "with", "operand": {{three}}}`, in("Other") + `, ["topic", "x"], {"operator": "with", "operand": {{three}}}`, `{"operator": "with", "operand": {{six}}}`,
				`{"operator": "with", "operand": 999999999}`, in("Public") + `, ["topic", "plan"], {"operator": "with", "operand": 999999999}`, `["with", "x"]`, `["with", "1"], ["with", "2"]`,
				in("Public") + `, ["is", "dm"]`, in("Public") + `, {"operator": "dm", "operand": [{{Noam}}]}`, in("Public") + `, {"operator": "is", "operand": "dm", "negated": true}`,
				`["channel", "Nowhere"]`, `["sender", "nobody@example.com"]`, `["is", "red"]`, `["channels", "red"]`, `["colour", "red"]`,
				`["channel"]`, `{"operator": "channel"}`, `{"operand": "x"}`, `"x"`, `{"operator": "channel", "operand": [1]}`, `{"operator": "dm", "operand": {}}`, `{"operator": "topic", "operand": 5}`, `{"operator": "topic", "operand": "x", "negated": 5}`,
			} {
				getMessages(r, "Mei", "["+narrow+"]", nil)
			}
			getMessages(r, "Gus", `[{"operator": "sender", "operand": {{Mei}}}, ["channels", "public"]]`, nil)
			getMessages(r, "Ada", `[{"operator": "sender", "operand": {{Mei}}}, ["channels", "public"]]`, nil)
			getMessages(r, "Ada", `[{"operator": "sender", "operand": {{Mei}}}]`, nil)
			getMessages(r, "Mei", "[", nil)
		},
	},
	{
		Area: "messages", Name: "who reads", Shows: "Messages from before someone came, while they were there, away and back, in each kind of channel",
		From:  []string{"test_message_fetch.py: IncludeHistoryTest.test_ok_to_include_history", "test_message_topics.py: TopicHistoryTest.test_topics_history", "test_message_fetch.py: GetOldMessagesTest.test_message_fetch_for_inaccessible_message_ids"},
		Waits: []string{"create-channel", "send-message", "subscribe", "unsubscribe", "get-messages", "get-message", "get-stream-topics"},
		Run: func(r *Run) {
			for _, kind := range []struct {
				name string
				more Values
			}{
				{"Public", nil}, {"Shared", Values{"invite_only": "true", "history_public_to_subscribers": "true"}},
				{"Protected", Values{"invite_only": "true", "history_public_to_subscribers": "false"}},
			} {
				more := Values{"subscribers": "[{{Ada}}]"}
				maps.Copy(more, kind.more)
				makeChannel(r, "Ada", kind.name, more)
				channel := `{"name": "` + kind.name + `"}`
				both := Values{"principals": "[{{Noam}}, {{Gus}}]"}
				say := func(when string) { post(r, "Ada", kind.name, when, kind.name+" "+when) }
				look := func() {
					for _, who := range []string{"Noam", "Gus", "Ines"} {
						getMessages(r, who, `[`+in(kind.name)+`, {"operator": "sender", "operand": {{Ada}}}]`, nil)
						getMessage(r, who, kind.name+" before", nil)
						getTopics(r, who, kind.name, nil)
					}
				}
				say("before")
				look()
				join(r, "Ada", channel, both)
				say("there")
				look()
				leave(r, "Ada", `"`+kind.name+`"`, both)
				for _, who := range []string{"Noam", "Gus"} {
					becomesRead(r, who, kind.name+" there")
				}
				say("away")
				look()
				join(r, "Ada", channel, both)
				say("back")
				look()
				getMessages(r, "Noam", `[{"operator": "sender", "operand": {{Ada}}}, {"operator": "is", "operand": "dm", "negated": true}]`, nil)
			}
		},
	},
}

func init() {
	Cases = append(Cases, Case{
		Area: "messages", Name: "preview", Shows: "Formatting before sending, including silent mentions and code",
		From: []string{"test_message_send.py: render_message_backend"}, Waits: []string{"render-message", "create-channel", "send-message"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			post(r, "Ada", "Tea", "Plan", "First")
			for _, body := range []string{"#**Tea** #**Tea>Plan** #**Tea>Nothing here** #**No such channel**", "@**Nobody at all** @*no such group*", "**Hello** @**Mei Tanaka**", "> @**all**\n\n`@**topic**`", "@_**Mei Tanaka** :smile:"} {
				r.Send(Request{Who: Key("Ada"), Method: "POST", Path: messages + "/render", Values: Values{"content": body}, Waits: "render-message"})
			}
		},
	}, Case{
		Area: "messages", Name: "mentions", Shows: "Mentions in history, events and flag operations, including direct wildcards",
		From:  []string{"test_message_send.py: wildcard mentions", "test_message_flags.py: mentions"},
		Waits: []string{"create-channel", "register-queue", "get-events", "send-message", "get-message", "get-messages", "update-message-flags-for-narrow"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			q := r.Queue("Mei", "message")
			post(r, "Ada", "Tea", "Plan", "@**Mei Tanaka**")
			post(r, "Mei", "Tea", "Plan", "Ready")
			post(r, "Ada", "Tea", "Plan", "@**topic** @**all**")
			write(r, "Ada", "Mei", "@**all**")
			write(r, "Ada", "Mei", "@**topic**")
			r.Settle()
			q.Read()
			getMessage(r, "Mei", "@**Mei Tanaka**", Values{"apply_markdown": "false"})
			const narrow = `[{"operator":"is","operand":"mentioned"}]`
			getMessages(r, "Mei", narrow, nil)
			setFlagIn(r, "Mei", "add", "read", narrow, nil)
			getMessages(r, "Mei", narrow, nil)
		},
	})
}
