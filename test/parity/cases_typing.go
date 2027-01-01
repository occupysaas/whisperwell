// Adapted from Zulip: zerver/tests/test_typing.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP cases.

package parity

func init() {
	typing := func(r *Run, who string, v Values) {
		r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/typing", Values: v, Waits: "set-typing-status"})
	}
	able := Values{"client_capabilities": `{"notification_settings_null": false, "stream_typing_notifications": true}`}
	Cases = append(Cases, Case{
		Area: "typing", Name: "who is typing", Shows: "Starting and stopping to write in a channel and a direct message, and who hears it",
		From:  []string{"test_typing.py: TypingHappyPathTestDirectMessages", "test_typing.py: TypingHappyPathTestStreams", "test_typing.py: TestSendTypingNotificationsSettings"},
		Waits: []string{"create-channel", "set-typing-status", "register-queue", "get-events", "update-settings", "send-message"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			ada := r.QueueWith("Ada", able, "typing")
			old := r.Queue("Ada", "typing")
			mei := r.QueueWith("Mei", able, "typing")
			for _, op := range []string{"start", "stop"} {
				typing(r, "Mei", Values{"op": op, "to": "[{{Ada}}]"})
				typing(r, "Mei", Values{"op": op, "type": "stream", "stream_id": "{{Tea}}", "topic": "Plan"})
			}
			typing(r, "Mei", Values{"op": "start", "type": "channel", "stream_id": "{{Tea}}", "topic": ""})
			r.Settle()
			ada.Read()
			old.Read()
			mei.Read()
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: "/api/v1/settings", Values: Values{"send_private_typing_notifications": "false", "send_stream_typing_notifications": "false"}, Waits: "update-settings"})
			typing(r, "Mei", Values{"op": "start", "to": "[{{Ada}}]"})
			typing(r, "Mei", Values{"op": "start", "type": "stream", "stream_id": "{{Tea}}", "topic": "Plan"})
		},
	}, Case{
		Area: "typing", Name: "wrongly", Shows: "What is refused",
		From:  []string{"test_typing.py: TypingValidateOperatorTest", "test_typing.py: TypingValidateToArgumentsTest", "test_typing.py: TypingValidateStreamIdTopicArgumentsTest"},
		Waits: []string{"create-channel", "set-typing-status"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"invite_only": "true"})
			for _, v := range []Values{
				{"to": "[{{Ada}}]"}, {"op": "foo", "to": "[{{Ada}}]"}, {"op": "start", "type": "invalid", "to": "[{{Ada}}]"}, {"op": "start", "to": "2"}, {"op": "start", "to": `["2", "3"]`},
				{"op": "start", "to": "[]"}, {"op": "start"}, {"op": "start", "to": "[999999999]"}, {"op": "start", "type": "stream", "topic": "Plan"},
				{"op": "start", "type": "stream", "stream_id": "x", "topic": "Plan"}, {"op": "start", "type": "stream", "stream_id": "{{Tea}}"},
				{"op": "start", "type": "stream", "stream_id": "999999999", "topic": "Plan"}, {"op": "start", "type": "stream", "stream_id": "{{Tea}}", "topic": "Plan"},
			} {
				typing(r, "Mei", v)
			}
		},
	}, Case{
		Area: "typing", Name: "an edit", Shows: "Starting and stopping to change a message",
		From:  []string{"test_typing.py: TypingMessageEditTest"},
		Waits: []string{"create-channel", "send-message", "set-typing-status-for-message-edit", "register-queue", "get-events"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			post(r, "Mei", "Tea", "Plan", "there")
			write(r, "Mei", "Ada", "direct")
			q := r.QueueWith("Ada", able, "typing_edit_message")
			for _, m := range []string{"there", "direct"} {
				for _, op := range []string{"start", "stop"} {
					r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/messages/{" + m + "}/typing", Values: Values{"op": op}, Waits: "set-typing-status-for-message-edit"})
				}
			}
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: "/api/v1/messages/{there}/typing", Values: Values{"op": "start"}, Waits: "set-typing-status-for-message-edit"})
			r.Send(Request{Who: Key("Noam"), Method: "POST", Path: "/api/v1/messages/{direct}/typing", Values: Values{"op": "start"}, Waits: "set-typing-status-for-message-edit"})
			r.Settle()
			q.Read()
		},
	})
}
