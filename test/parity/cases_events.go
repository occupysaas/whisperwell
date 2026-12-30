// Adapted from Zulip: zerver/tests/test_event_queue.py,
// zerver/tests/test_event_system.py and zerver/tests/test_tornado.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import "fmt"

func init() {
	queues := []string{"register-queue", "get-events", "send-message"}
	Cases = append(Cases,
		Case{
			Area: "events", Name: "registering", Shows: "What a program may ask for when it registers, and what is refused",
			From: []string{"test_event_system.py: EventsEndpointTest", "test_event_system.py: GetEventsTest"}, Waits: []string{"register-queue"},
			Run: func(r *Run) {
				for _, values := range []Values{
					{"fetch_event_types": "[]"},
					{"event_types": `["message"]`},
					{"event_types": `["message"]`, "idle_queue_timeout": `"mobile"`},
					{"event_types": `["message"]`, "idle_queue_timeout": "60"},
					{"event_types": `["message"]`, "idle_queue_timeout": "999999"},
					{"event_types": `["message"]`, "idle_queue_timeout": "0"},
					{"event_types": `["message"]`, "idle_queue_timeout": `"desktop"`},
					{"event_types": `message`},
					{"event_types": `["nothing"]`},
					{"event_types": `[]`, "narrow": `[["is", "dm"]]`},
					{"event_types": `[]`, "narrow": `[["near", "1"]]`},
					{"event_types": `[]`, "narrow": `[["is", "followed"]]`},
					{"event_types": `[]`, "client_capabilities": `{"notification_settings_null": true, "empty_topic_name": true}`},
					{"event_types": `[]`, "client_capabilities": `[]`},
					{"event_types": `[]`, "all_public_streams": "true"},
				} {
					r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/register", Values: values, Waits: "register-queue"})
				}
				r.Send(Request{Who: Key("Gus"), Method: "POST", Path: "/api/v1/register", Values: Values{"event_types": "[]", "all_public_streams": "true"}, Waits: "register-queue"})
			},
		},
		Case{
			Area: "events", Name: "queues", Shows: "What a program confirms with its next request, and whose queue it is",
			From: []string{"test_event_queue.py: EventQueueTest", "test_event_system.py: GetEventsTest"}, Waits: append([]string{"delete-queue"}, queues...),
			Run: func(r *Run) {
				q := r.Queue("Mei", "message")
				q.Try("Mei", "GET", Values{"dont_block": "true"})
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "x"})
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "-1"})
				q.Try("Noam", "GET", Values{"dont_block": "true", "last_event_id": "-1"})
				q.Try("Noam", "DELETE", Values{})
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/events", Waits: "get-events", Values: Values{"last_event_id": "-1", "queue_id": "00000000-0000-4000-8000-000000000000", "dont_block": "true"}})
				write(r, "Noam", "Mei", "one")
				r.Settle()
				q.Read()
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "last"})
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "-1"})
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "900000000000000"})
				q.Try("Mei", "DELETE", Values{})
				q.Try("Mei", "DELETE", Values{})
				q.Try("Mei", "GET", Values{"dont_block": "true", "last_event_id": "last"})
			},
		},
		Case{
			Area: "events", Name: "channels", Shows: "Who gets a message to a channel, and with which filters",
			From:  []string{"test_event_queue.py: EventQueueTest"},
			Waits: append([]string{"create-channel"}, queues...),
			Run: func(r *Run) {
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}},{{Gus}}]"})
				makeChannel(r, "Ada", "Plan", Values{"subscribers": "[{{Ada}},{{Mei}}]", "invite_only": "true"})
				all := []*Queue{}
				for _, name := range []string{"Ada", "Ines", "Mei", "Gus"} {
					all = append(all, r.Queue(name, "message"))
				}
				for _, more := range []Values{
					{"all_public_streams": "true"},
					{"narrow": `[["channel", "tea"]]`},
					{"narrow": `[["stream", "Plan"]]`},
					{"narrow": `[["topic", "LUNCH"]]`, "apply_markdown": "true"},
					{"narrow": `[["is", "resolved"]]`},
				} {
					all = append(all, r.QueueWith("Ines", more, "message"))
				}
				all = append(all, r.QueueWith("Mei", Values{"client_capabilities": `{"notification_settings_null": true, "empty_topic_name": true}`, "client_gravatar": "false"}, "message"))
				for i, topic := range []string{"Lunch", "✔ Lunch", ""} {
					post(r, "Ada", "Tea", topic, fmt.Sprint("tea ", i))
				}
				post(r, "Mei", "Plan", "Secret", "plan")
				r.Settle()
				for _, q := range all {
					q.Read()
				}
			},
		},
	)
}
