// Adapted from Zulip: zerver/tests/test_widgets.py and zerver/tests/test_submessage.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: HTTP cases.

package parity

func init() {
	Cases = append(Cases, Case{
		Area: "polls", Name: "votes", Shows: "Making a poll, voting, adding an option and changing the question",
		From: []string{"test_widgets.py: WidgetContentTestCase", "test_submessage.py: TestBasics"}, Waits: []string{"change-poll", "create-channel", "send-message", "get-messages", "update-message", "register-queue", "get-events"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Polls", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			q := r.Queue("Mei", "message", "submessage")
			trySending(r, "Mei", Values{"type": "channel", "to": "{{Polls}}", "topic": "food", "content": "/poll  Lunch \"now\"?\n* Soup\n-Rice\n\n- - Dash\nSoup"}).Name("message", "id", "poll")
			trySending(r, "Mei", Values{"type": "channel", "to": "{{Polls}}", "topic": "food", "content": "/poll\nOnly options"}).Name("message", "id", "bare")
			trySending(r, "Mei", Values{"type": "channel", "to": "{{Polls}}", "topic": "food", "content": "/polls no"}).Name("message", "id", "plain")
			change := func(who, message, content string) {
				r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/submessage", Values: Values{"message_id": "{{" + message + "}}", "msg_type": "widget", "content": content}, Waits: "change-poll"})
			}
			change("Ada", "poll", `{"type":"vote","key":"canned,0","vote":1}`)
			change("Mei", "poll", `{"type":"vote","key":"canned,1","vote":1}`)
			change("Ada", "poll", `{"type":"new_option","option":"Bread","idx":1}`)
			change("Mei", "poll", `{"type":"question","question":"Lunch?"}`)
			// Each of these is refused.
			change("Ada", "poll", `{"type":"question","question":"Mine?"}`)
			for _, content := range []string{`{`, `[]`, `{}`, `{"type":1}`, `{"type":"dance"}`, `{"type":"vote","key":"canned,0"}`, `{"type":"vote","key":"canned,0","vote":2}`,
				`{"type":"vote","key":"canned,0","vote":1,"more":1}`, `{"type":"new_option","option":"Tea","idx":-1}`, `{"type":"new_option","option":"Tea","idx":1001}`, `{"type":"new_option","option":"Tea","idx":"1"}`} {
				change("Ada", "poll", content)
			}
			change("Ada", "plain", `{"type":"vote","key":"canned,0","vote":1}`)
			change("Noam", "poll", `{"type":"vote","key":"canned,0","vote":1}`)
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: "/api/v1/messages/{poll}", Values: Values{"content": "/poll Else?"}, Waits: "update-message"})
			getMessages(r, "Mei", `[["channel","Polls"],["topic","food"]]`, nil)
			r.Settle()
			q.Read()
		},
	})
}
