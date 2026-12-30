// Adapted from Zulip: zerver/tests/test_user_topics.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

func setTopic(r *Run, who, channel, topic, policy string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/user_topics", Waits: "update-user-topic",
		Values: Values{"stream_id": "{{" + channel + "}}", "topic": topic, "visibility_policy": policy}})
}

func muteTopic(r *Run, who, op string, values Values) {
	all := Values{"op": op}
	for name, value := range values {
		all[name] = value
	}
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: people + "/me/subscriptions/muted_topics", Values: all, Waits: "mute-topic"})
}

// getState asks for one kind of the state of a program that starts.
func getState(r *Run, who, kind, field string, more Values) {
	values := Values{"event_types": "[]", "fetch_event_types": `["` + kind + `"]`}
	for name, value := range more {
		values[name] = value
	}
	r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/register", Waits: "register-queue", Only: []string{field}, Values: values})
}

func init() {
	waits := []string{"send-message", "get-messages", "create-channel", "register-queue", "update-user-topic", "mark-all-as-read", "update-message-flags-for-narrow"}
	from := "test_user_topics.py: "
	quiet := func(r *Run) { // Zulip writes to new people
		for _, who := range []string{"Ada", "Mei", "Gus"} {
			r.ask(Request{Who: Key(who), Method: "POST", Path: "/api/v1/mark_all_as_read", Waits: "mark-all-as-read"})
		}
	}
	silence := func(r *Run, who, channel, value string) { setOwn(r, who, channel, "is_muted", value) }
	Cases = append(Cases,
		Case{
			Area: "topics", Name: "settings", Shows: "Topics that someone mutes, unmutes or follows, and what isn't possible",
			From:  []string{from + "MutedTopicsTests", from + "UnmutedTopicsTests", from + "UserTopicsTests.test_invalid_visibility_policy", from + "MutedTopicsTestsDeprecated"},
			Waits: append([]string{"mute-topic"}, waits...),
			Run: func(r *Run) {
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				makeChannel(r, "Ada", "Closed", Values{"subscribers": "[{{Ada}}]", "invite_only": "true"})
				setTopic(r, "Mei", "Tea", "Plan", "1")
				getState(r, "Mei", "user_topic", "user_topics", nil)
				getState(r, "Mei", "muted_topics", "muted_topics", nil)
				setTopic(r, "Mei", "Tea", "PLAN", "3")
				getState(r, "Mei", "user_topic", "user_topics", nil)
				setTopic(r, "Mei", "Tea", "plan", "0")
				getState(r, "Mei", "user_topic", "user_topics", nil)
				setTopic(r, "Mei", "Tea", "", "2")
				getState(r, "Mei", "user_topic", "user_topics", nil)
				setTopic(r, "Mei", "Tea", "general chat", "1")
				getState(r, "Mei", "user_topic", "user_topics", Values{"client_capabilities": `{"notification_settings_null": true, "empty_topic_name": true}`})
				getState(r, "Mei", "muted_topics", "muted_topics", nil)
				setTopic(r, "Mei", "Tea", "Nothing", "0")
				setTopic(r, "Mei", "Tea", "Plan", "4")
				setTopic(r, "Mei", "Tea", "a topic with more than the sixty characters that one can have", "1")
				setTopic(r, "Mei", "Closed", "Plan", "1")
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_topics", Waits: "update-user-topic", Values: Values{"stream_id": "999999999", "topic": "Plan", "visibility_policy": "0"}})
				muteTopic(r, "Mei", "add", Values{"stream": "Tea", "topic": "Old"})
				muteTopic(r, "Mei", "remove", Values{"stream_id": "{{Tea}}", "topic": "Old"})
				muteTopic(r, "Mei", "add", Values{"stream": "Closed", "topic": "Old"})
				muteTopic(r, "Mei", "remove", Values{"stream": "Nowhere", "topic": "Old"})
				muteTopic(r, "Mei", "add", Values{"stream": "Tea", "stream_id": "{{Tea}}", "topic": "Old"})
				muteTopic(r, "Mei", "add", Values{"topic": "Old"})
			},
		},
		Case{
			Area: "topics", Name: "following", Shows: "Topics that someone follows or unmutes because they write there",
			From:  []string{from + "AutomaticallyFollowTopicsTests", from + "AutomaticallyUnmuteTopicsTests"},
			Waits: append([]string{"update-subscription-settings"}, waits...),
			Run: func(r *Run) {
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				post(r, "Mei", "Tea", "Plan", "first")
				post(r, "Mei", "Tea", "plan", "second")
				post(r, "Ada", "Tea", "PLAN", "third")
				setTopic(r, "Ada", "Tea", "Plan", "1")
				post(r, "Ada", "Tea", "Plan", "in a muted topic")
				silence(r, "Ada", "Tea", "true")
				post(r, "Ada", "Tea", "Plan", "in a muted channel")
				post(r, "Ada", "Tea", "Plan", "again")
				setTopic(r, "Ada", "Tea", "Plan", "0")
				post(r, "Ada", "Tea", "Plan", "once more")
				post(r, "Ada", "Tea", "Lunch", "a new topic")
				getState(r, "Ada", "user_topic", "user_topics", nil)
				write(r, "Ada", "Mei", "direct")
			},
		},
		Case{
			Area: "topics", Name: "filters", Shows: "Filters for topics that are followed or muted, the first unread message, and counts",
			From:  []string{"test_message_fetch.py: NarrowBuilderTest.test_add_term_using_is_operator_for_followed_topics", "test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_muted_topics", "test_message_fetch.py: GetOldMessagesTest.test_exclude_muting_conditions"},
			Waits: append([]string{"update-subscription-settings"}, waits...),
			Run: func(r *Run) {
				quiet(r)
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				makeChannel(r, "Ada", "Cake", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				for _, channel := range []string{"Tea", "Cake"} {
					for _, topic := range []string{"muted", "unmuted", "followed", "usual"} {
						post(r, "Ada", channel, topic, channel+" "+topic)
					}
					setTopic(r, "Mei", channel, "muted", "1")
					setTopic(r, "Mei", channel, "unmuted", "2")
					setTopic(r, "Mei", channel, "followed", "3")
				}
				silence(r, "Mei", "Cake", "true")
				for _, filter := range []string{
					`{"operator": "is", "operand": "followed"}`, `{"operator": "is", "operand": "muted"}`, `{"operator": "in", "operand": "home"}`,
					`{"operator": "is", "operand": "followed", "negated": true}`, `{"operator": "is", "operand": "muted", "negated": true}`, `{"operator": "in", "operand": "home", "negated": true}`,
					`{"operator": "in", "operand": "all"}`,
				} {
					getMessages(r, "Mei", "["+in("Tea")+", "+filter+"]", nil)
					getMessages(r, "Mei", "["+in("Cake")+", "+filter+"]", nil)
				}
				getMessages(r, "Mei", `[{"operator": "is", "operand": "followed"}]`, nil)
				getMessages(r, "Mei", `[{"operator": "is", "operand": "muted"}]`, nil)
				getMessages(r, "Mei", `[{"operator": "in", "operand": "nowhere"}]`, nil)
				getMessages(r, "Mei", "[]", Values{"anchor": "first_unread", "num_before": "0", "num_after": "1"})
				getMessages(r, "Mei", "["+in("Cake")+"]", Values{"anchor": "first_unread", "num_before": "0", "num_after": "1"})
				getUnread(r, "Mei")
			},
		},
		Case{
			Area: "topics", Name: "events", Shows: "What programs hear about topics, and recent conversations",
			From:  []string{"test_events.py: NormalActionsTest.test_muted_topics_events"},
			Waits: append([]string{"get-events"}, waits...),
			Run: func(r *Run) {
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				both := r.Queue("Mei", "user_topic", "muted_topics")
				old := r.Queue("Mei", "muted_topics")
				listen := func() { r.Settle(); both.Read(); old.Read() }
				setTopic(r, "Mei", "Tea", "Plan", "1")
				listen()
				setTopic(r, "Mei", "Tea", "Plan", "1")
				setTopic(r, "Mei", "Tea", "Plan", "3")
				listen()
				setTopic(r, "Mei", "Tea", "Plan", "0")
				setTopic(r, "Mei", "Tea", "", "1")
				listen()
				post(r, "Mei", "Tea", "Lunch", "a new topic")
				listen()
			},
		},
	)
}
