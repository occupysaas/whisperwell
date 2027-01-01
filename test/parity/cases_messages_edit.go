// Adapted from Zulip: zerver/tests/test_message_move_topic.py, zerver/tests/test_message_move_stream.py, zerver/tests/test_message_edit.py and zerver/tests/test_message_delete.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: HTTP cases.

package parity

func init() {
	Cases = append(Cases, Case{
		Area: "messages", Name: "edit history", Shows: "Edit with the same topic, stale content and history for another reader",
		From: []string{"test_message_edit.py"}, Waits: []string{"create-channel", "send-message", "update-message", "get-message", "get-message-history", "register-queue", "get-events"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Edits", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			post(r, "Mei", "Edits", "test", "before")
			q := r.Queue("Ada", "update_message")
			const path = "/api/v1/messages/{before}"
			r.Send(Request{Who: Key("Ada"), Method: "PATCH", Path: path, Values: Values{"content": "other"}, Waits: "update-message"})
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: path, Values: Values{"content": "after", "topic": "test", "stream_id": "{{Edits}}"}, Waits: "update-message"})
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: path, Values: Values{"content": "late", "prev_content_sha256": "wrong"}, Waits: "update-message"})
			getMessage(r, "Ada", "before", nil)
			r.Send(Request{Who: Key("Ada"), Method: "GET", Path: path + "/history", Waits: "get-message-history"})
			r.Settle()
			q.Read()
		},
	}, Case{
		Area: "messages", Name: "delete events", Shows: "Delete a direct message with both versions of the event",
		From: []string{"test_message_delete.py"}, Waits: []string{"send-message", "delete-message", "get-message", "register-queue", "get-events"},
		Run: func(r *Run) {
			write(r, "Mei", "Ada", "gone")
			q := r.Queue("Ada", "delete_message")
			bulk := r.QueueWith("Mei", Values{"client_capabilities": `{"notification_settings_null": false, "bulk_message_deletion": true}`}, "delete_message")
			r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: "/api/v1/messages/{gone}", Waits: "delete-message"})
			getMessage(r, "Ada", "gone", nil)
			r.Settle()
			q.Read()
			bulk.Read()
		},
	}, Case{
		Area: "messages", Name: "delete a topic", Shows: "Delete all messages in a topic, as an administrator and as others",
		From: []string{"test_message_topics.py"}, Waits: []string{"create-channel", "send-message", "delete-topic", "update-user-topic", "get-stream-topics", "register-queue", "get-events"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			for _, text := range []string{"one", "two"} {
				post(r, "Mei", "Tea", "Plan", text)
			}
			post(r, "Mei", "Tea", "Other", "stays")
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_topics", Values: Values{"stream_id": "{{Tea}}", "topic": "Plan", "visibility_policy": "1"}, Waits: "update-user-topic"})
			const path = "/api/v1/streams/{Tea}/delete_topic"
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: path, Values: Values{"topic_name": "Plan"}, Waits: "delete-topic"})
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: path, Waits: "delete-topic"})
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: "/api/v1/streams/999999/delete_topic", Values: Values{"topic_name": "Plan"}, Waits: "delete-topic"})
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: path, Values: Values{"topic_name": "Nothing"}, Waits: "delete-topic"})
			q := r.QueueWith("Mei", Values{"client_capabilities": `{"notification_settings_null": false, "bulk_message_deletion": true}`}, "delete_message", "user_topic")
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: path, Values: Values{"topic_name": "plan"}, Waits: "delete-topic"})
			r.Settle()
			q.Read()
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/users/me/{Tea}/topics", Waits: "get-stream-topics"})
		},
	})
}

func init() {
	for _, mode := range []string{"change_one", "change_later", "change_all", "resolve"} {
		Cases = append(Cases, Case{
			Area: "messages", Name: "move " + mode, Shows: "Move messages and inspect history with " + mode,
			From:  []string{"test_message_move_topic.py", "test_message_move_stream.py"},
			Waits: []string{"create-channel", "send-message", "update-message", "get-message", "get-message-history"},
			Run: func(r *Run) {
				for _, name := range []string{"Tea", "Coffee"} {
					makeChannel(r, "Ada", name, Values{"subscribers": "[{{Ada}},{{Mei}}]"})
				}
				for _, text := range []string{"first", "middle", "last"} {
					post(r, "Mei", "Tea", "Plan", text)
				}
				v := Values{"topic": "Next", "propagate_mode": mode, "send_notification_to_new_thread": "false"}
				switch mode {
				case "resolve":
					v = Values{"topic": "✔ Plan", "propagate_mode": "change_all"}
				case "change_later", "change_all":
					v["stream_id"] = "{{Coffee}}"
				}
				const path = "/api/v1/messages/{middle}"
				r.Send(Request{Who: Key("Ada"), Method: "PATCH", Path: path, Values: v, Waits: "update-message"})
				for _, text := range []string{"first", "middle", "last"} {
					getMessage(r, "Mei", text, nil)
				}
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: path + "/history", Waits: "get-message-history"})
			},
		})
	}
}
