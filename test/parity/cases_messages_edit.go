// Adapted from Zulip: zerver/tests/test_message_edit.py and zerver/tests/test_message_delete.py,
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
	})
}
