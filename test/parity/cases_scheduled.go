// Adapted from Zulip: zerver/tests/test_scheduled_messages.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP cases.

package parity

func init() {
	const path, at, later = "/api/v1/scheduled_messages", "4102444800", "4102448400"
	waits := []string{"create-channel", "create-scheduled-message", "update-scheduled-message", "delete-scheduled-message", "get-scheduled-messages", "register-queue", "get-events", "send-message"}
	plan := func(r *Run, who, name string, v Values) {
		v["scheduled_delivery_timestamp"] = at
		r.Send(Request{Who: Key(who), Method: "POST", Path: path, Values: v, Waits: "create-scheduled-message"}).Name("scheduled", "scheduled_message_id", name)
	}
	change := func(r *Run, who, name string, v Values) {
		r.Send(Request{Who: Key(who), Method: "PATCH", Path: path + "/{" + name + "}", Values: v, Waits: "update-scheduled-message"})
	}
	list := func(r *Run, who string) {
		r.Send(Request{Who: Key(who), Method: "GET", Path: path, Waits: "get-scheduled-messages"})
	}
	Cases = append(Cases, Case{
		Area: "scheduled", Name: "later", Shows: "Planning a message, changing it and deleting it, with the events",
		From:  []string{"test_scheduled_messages.py: ScheduledMessageTest"},
		Waits: waits,
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			q := r.Queue("Mei", "scheduled_messages")
			heard := func() {
				r.Settle()
				q.Read()
			}
			plan(r, "Mei", "first", Values{"type": "channel", "to": "{{Tea}}", "topic": "Plan", "content": "Hello **all**"})
			heard()
			plan(r, "Mei", "second", Values{"type": "direct", "to": "[{{Ada}},{{Mei}}]", "content": "Hello"})
			heard()
			plan(r, "Mei", "third", Values{"type": "private", "to": "[{{Mei}}]", "content": "To me"})
			heard()
			list(r, "Mei")
			change(r, "Mei", "first", Values{"type": "direct", "to": "[{{Ada}}]"})
			heard()
			change(r, "Mei", "first", Values{"topic": "Ignored"})
			heard()
			change(r, "Mei", "first", Values{"type": "stream", "to": "{{Tea}}", "topic": "Other"})
			heard()
			change(r, "Mei", "first", Values{"content": "Changed", "scheduled_delivery_timestamp": later})
			heard()
			change(r, "Mei", "first", Values{"topic": "Last"})
			heard()
			list(r, "Mei")
			getState(r, "Mei", "scheduled_messages", "scheduled_messages", nil)
			r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: path + "/{second}", Waits: "delete-scheduled-message"})
			heard()
			list(r, "Mei")
		},
	}, Case{
		Area: "scheduled", Name: "wrongly", Shows: "What is refused",
		From:  []string{"test_scheduled_messages.py: ScheduledMessageTest"},
		Waits: waits,
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"invite_only": "true"})
			for _, v := range []Values{
				{"type": "channel", "to": "{{Tea}}", "topic": "Plan", "content": "x"}, {"type": "channel", "to": "[{{Tea}}]", "topic": "Plan", "content": "x"},
				{"type": "direct", "to": "{{Ada}}", "content": "x"}, {"type": "direct", "to": `["ada@example.com"]`, "content": "x"}, {"type": "direct", "to": "[]", "content": "x"},
				{"type": "direct", "to": "[{{Ada}}]", "content": " "}, {"type": "odd", "to": "[{{Ada}}]", "content": "x"}, {"type": "direct", "to": "[{{Ada}}]"}, {"type": "direct", "content": "x"},
				{"type": "direct", "to": "[999999999]", "content": "x"},
			} {
				v["scheduled_delivery_timestamp"] = at
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: path, Values: v, Waits: "create-scheduled-message"})
			}
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: path, Values: Values{"type": "direct", "to": "[{{Ada}}]", "content": "x", "scheduled_delivery_timestamp": "1000"}, Waits: "create-scheduled-message"})
			plan(r, "Mei", "one", Values{"type": "direct", "to": "[{{Ada}}]", "content": "x"})
			change(r, "Mei", "one", Values{})
			change(r, "Mei", "one", Values{"type": "direct"})
			change(r, "Mei", "one", Values{"type": "channel", "to": "{{Tea}}"})
			change(r, "Mei", "one", Values{"scheduled_delivery_timestamp": "1000"})
			change(r, "Ada", "one", Values{"content": "y"})
			r.Send(Request{Who: Key("Ada"), Method: "DELETE", Path: path + "/{one}", Waits: "delete-scheduled-message"})
		},
	})
}
