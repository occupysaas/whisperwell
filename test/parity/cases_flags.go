// Adapted from Zulip: zerver/tests/test_message_flags.py and
// zerver/tests/test_read_receipts.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import "strings"

// named puts names of messages in a list.
func named(all ...string) string { return "[{{" + strings.Join(all, "}},{{") + "}}]" }

func setFlag(r *Run, who, op, flag, list string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: messages + "/flags", Values: Values{"op": op, "flag": flag, "messages": list}, Waits: "update-message-flags"})
}

func setFlagIn(r *Run, who, op, flag, narrow string, more Values) {
	values := Values{"op": op, "flag": flag, "narrow": narrow, "anchor": "oldest", "num_before": "0", "num_after": "10"}
	for name, value := range more {
		values[name] = value
	}
	r.Send(Request{Who: Key(who), Method: "POST", Path: messages + "/flags/narrow", Values: values, Waits: "update-message-flags-for-narrow"})
}

func readPlace(r *Run, who, what string, values Values) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/mark_" + what + "_as_read", Values: values, Waits: "mark-" + what + "-as-read"})
}

// getUnread asks what someone hasn't read, as a program that starts does.
func getUnread(r *Run, who string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/register", Waits: "register-queue", Only: []string{"unread_msgs"},
		Values: Values{"event_types": "[]", "fetch_event_types": `["message", "update_message_flags"]`}})
}

func init() {
	const unread, starred = `{"operator": "is", "operand": "unread"}`, `{"operator": "is", "operand": "starred"}`
	waits := []string{"send-message", "get-messages", "create-channel", "register-queue", "update-message-flags", "update-message-flags-for-narrow", "mark-all-as-read"}
	from := "test_message_flags.py: "
	// some makes a channel with Ada, Mei and Gus, and messages in it and between people.
	some := func(r *Run) {
		for _, who := range []string{"Ada", "Mei", "Gus", "Noam"} { // Zulip writes to new people, and stars something for them
			r.ask(Request{Who: Key(who), Method: "POST", Path: "/api/v1/mark_all_as_read", Waits: "mark-all-as-read"})
			r.ask(Request{Who: Key(who), Method: "POST", Path: messages + "/flags/narrow", Waits: "update-message-flags-for-narrow",
				Values: Values{"op": "remove", "flag": "starred", "narrow": "[]", "anchor": "newest", "num_before": "100", "num_after": "0"}})
		}
		makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}, {{Gus}}]"})
		makeChannel(r, "Ada", "Closed", Values{"subscribers": "[{{Ada}}]", "invite_only": "true"})
		post(r, "Ada", "Tea", "Plan", "one")
		post(r, "Ada", "Tea", "plan", "two")
		post(r, "Ada", "Tea", "Lunch", "three")
		post(r, "Ada", "Closed", "Plan", "hidden")
		write(r, "Ada", "Mei", "direct")
		write(r, "Ada", "Mei,Gus", "group")
	}
	Cases = append(Cases,
		Case{
			Area: "flags", Name: "unread", Shows: "What counts as unread, and each way to mark it as read or unread",
			From:  []string{from + "UnreadCountTests", from + "MarkAllAsReadEndpointTest", from + "FixUnreadTests", from + "GetUnreadMsgsTest"},
			Waits: append([]string{"mark-stream-as-read", "mark-topic-as-read"}, waits...),
			Run: func(r *Run) {
				some(r)
				getUnread(r, "Mei")
				getMessages(r, "Mei", "["+in("Tea")+"]", nil)
				setFlag(r, "Mei", "add", "read", named("one", "direct"))
				getUnread(r, "Mei")
				setFlag(r, "Mei", "remove", "read", named("one"))
				readPlace(r, "Mei", "topic", Values{"stream_id": "{{Tea}}", "topic_name": "PLAN"})
				getUnread(r, "Mei")
				readPlace(r, "Mei", "topic", Values{"stream_id": "{{Tea}}", "topic_name": "Nothing"})
				readPlace(r, "Mei", "topic", Values{"stream_id": "{{Closed}}", "topic_name": "Plan"})
				readPlace(r, "Mei", "stream", Values{"stream_id": "{{Closed}}"})
				readPlace(r, "Mei", "stream", Values{"stream_id": "{{Tea}}"})
				getUnread(r, "Mei")
				setFlagIn(r, "Mei", "remove", "read", "["+in("Tea")+"]", nil)
				setFlagIn(r, "Mei", "remove", "read", "["+in("Tea")+"]", nil)
				setFlagIn(r, "Mei", "add", "read", "["+in("Tea")+`, {"operator": "topic", "operand": "Plan"}]`, Values{"anchor": "{{two}}", "include_anchor": "false", "num_before": "5", "num_after": "0"})
				getUnread(r, "Mei")
				readPlace(r, "Mei", "all", nil)
				getUnread(r, "Mei")
				getUnread(r, "Gus")
			},
		},
		Case{
			Area: "flags", Name: "stars and others", Shows: "Other flags, those that nobody can set, and messages that someone may not read",
			From:  []string{from + "MessageAccessTests", from + "MarkUnreadTest", from + "PersonalMessagesFlagTest"},
			Waits: waits,
			Run: func(r *Run) {
				some(r)
				setFlag(r, "Mei", "add", "starred", named("one", "direct"))
				setFlag(r, "Mei", "add", "collapsed", named("one"))
				getMessages(r, "Mei", "["+starred+"]", nil)
				setFlag(r, "Mei", "remove", "starred", named("direct"))
				// Not starred_messages of a new program: Zulip stars messages for new people there
				// that is:starred doesn't find.
				getMessages(r, "Mei", "["+starred+"]", nil)
				setFlag(r, "Mei", "add", "starred", named("one", "hidden"))
				setFlag(r, "Mei", "add", "starred", "[999999999]")
				setFlag(r, "Mei", "add", "read", named("hidden"))
				for _, flag := range []string{"historical", "mentioned", "red"} {
					setFlag(r, "Mei", "add", flag, named("one"))
				}
				setFlag(r, "Mei", "turn", "starred", named("one"))
				setFlag(r, "Mei", "add", "starred", "one")
				setFlagIn(r, "Mei", "add", "read", "[]", Values{"num_after": "-1"})
				setFlagIn(r, "Mei", "add", "read", "[]", Values{"num_before": "1", "include_anchor": "false"})
			},
		},
		Case{
			Area: "flags", Name: "filters", Shows: "Filters for unread messages and stars, and lists that begin at the first unread message",
			From:  []string{"test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_some_unread_messages", "test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_no_unread_messages"},
			Waits: waits,
			Run: func(r *Run) {
				some(r)
				getMessages(r, "Mei", "[]", Values{"anchor": "first_unread", "num_before": "0", "num_after": "1"})
				setFlag(r, "Mei", "add", "read", named("one", "two", "direct"))
				setFlag(r, "Mei", "add", "starred", named("two", "three"))
				for _, narrow := range []string{
					"[" + unread + "]", "[" + starred + "]", "[" + unread + "," + starred + "]", "[" + in("Tea") + "," + unread + "]",
					"[" + in("Tea") + "," + strings.TrimSuffix(unread, "}") + `, "negated": true}]`, "[" + in("Tea") + "," + strings.TrimSuffix(starred, "}") + `, "negated": true}]`,
					"[" + unread + `, {"operator": "is", "operand": "dm"}]`,
				} {
					getMessages(r, "Mei", narrow, nil)
				}
				getMessages(r, "Mei", "[]", Values{"anchor": "first_unread", "num_before": "2", "num_after": "1"})
				getMessages(r, "Mei", "["+in("Tea")+`, {"operator": "topic", "operand": "Plan"}]`, Values{"anchor": "first_unread", "num_before": "2", "num_after": "1"})
				getMessages(r, "Mei", "[]", Values{"anchor": "", "use_first_unread_anchor": "true", "num_before": "1", "num_after": "0"})
			},
		},
		Case{
			Area: "flags", Name: "coming late", Shows: "Messages from before someone joined, and who has read a message",
			From:  []string{from + "MarkUnreadTest", "test_read_receipts.py: TestReadReceipts"},
			Waits: append([]string{"get-read-receipts", "subscribe"}, waits...),
			Run: func(r *Run) {
				some(r)
				receipts := func(who, message string) {
					r.Send(Request{Who: Key(who), Method: "GET", Path: messages + "/" + place(message) + "/read_receipts", Waits: "get-read-receipts"})
				}
				getMessages(r, "Noam", "["+in("Tea")+"]", nil)
				setFlag(r, "Noam", "remove", "read", named("one", "two"))
				join(r, "Noam", `{"name": "Tea"}`, nil)
				getUnread(r, "Noam")
				setFlag(r, "Noam", "remove", "read", named("one"))
				getUnread(r, "Noam")
				getMessages(r, "Noam", "["+in("Tea")+"]", nil)
				getMessages(r, "Noam", "["+in("Tea")+","+unread+"]", nil)
				receipts("Ada", "two")
				setFlag(r, "Mei", "add", "read", named("two"))
				receipts("Ada", "two")
				receipts("Mei", "two")
				receipts("Mei", "hidden")
			},
		},
		Case{
			Area: "flags", Name: "events", Shows: "What the other programs of a person hear",
			From:  []string{"test_events.py: NormalActionsTest"},
			Waits: append([]string{"get-events", "mark-stream-as-read"}, waits...),
			Run: func(r *Run) {
				some(r)
				q := r.QueueWith("Mei", Values{"client_capabilities": `{"notification_settings_null": true, "empty_topic_name": true}`}, "update_message_flags", "message")
				listen := func() { r.Settle(); q.Read() }
				setFlag(r, "Mei", "add", "read", named("one", "two", "direct", "group"))
				listen()
				setFlag(r, "Mei", "remove", "read", named("one", "direct", "group"))
				listen()
				setFlag(r, "Mei", "add", "starred", named("three"))
				setFlag(r, "Mei", "remove", "starred", named("three"))
				listen()
				readPlace(r, "Mei", "stream", Values{"stream_id": "{{Tea}}"})
				listen()
				readPlace(r, "Mei", "all", nil)
				listen()
				trySending(r, "Mei", Values{"type": "channel", "to": "{{Tea}}", "topic": "Plan", "content": "mine", "read_by_sender": "true"}).Name("message", "id", "mine")
				trySending(r, "Mei", Values{"type": "channel", "to": "{{Tea}}", "topic": "Plan", "content": "not mine", "read_by_sender": "false"}).Name("message", "id", "not mine")
				listen()
			},
		},
	)
}
