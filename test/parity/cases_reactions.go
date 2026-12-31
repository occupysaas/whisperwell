// Adapted from Zulip: zerver/tests/test_reactions.py and zerver/tests/test_realm_emoji.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: HTTP cases.

package parity

import (
	"bytes"
	"image"
	"image/png"
)

func init() {
	Cases = append(Cases, Case{
		Area: "reactions", Name: "votes", Shows: "Two names for one reaction, duplicate votes and removal",
		From: []string{"test_reactions.py: DefaultEmojiReactionTests"}, Waits: []string{"add-reaction", "remove-reaction", "create-channel", "send-message", "get-messages", "register-queue", "get-events"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Votes", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			trySending(r, "Mei", Values{"type": "channel", "to": "{{Votes}}", "topic": "test", "content": "hello"}).Name("message", "id", "vote")
			q := r.Queue("Mei", "reaction")
			vote := func(who, method, name, op string) {
				r.Send(Request{Who: Key(who), Method: method, Path: "/api/v1/messages/{vote}/reactions", Values: Values{"emoji_name": name}, Waits: op})
			}
			vote("Mei", "POST", "like", "add-reaction")
			vote("Ada", "POST", "+1", "add-reaction")
			vote("Mei", "POST", "+1", "add-reaction")
			getMessages(r, "Mei", `[["has","reaction"]]`, nil)
			vote("Ada", "DELETE", "like", "remove-reaction")
			vote("Ada", "DELETE", "like", "remove-reaction")
			r.Settle()
			q.Read()
		},
	}, Case{
		Area: "reactions", Name: "custom emoji", Shows: "Upload, list and turn off an emoji",
		From: []string{"test_realm_emoji.py: RealmEmojiTest"}, Waits: []string{"upload-custom-emoji", "get-custom-emoji", "deactivate-custom-emoji", "register-queue", "get-events", "send-message"},
		Run: func(r *Run) {
			q := r.QueueWith("Mei", Values{"fetch_event_types": `["realm_emoji"]`}, "realm_emoji")
			individual := r.QueueWith("Ada", Values{"client_capabilities": `{"notification_settings_null":true,"individual_emoji_changes":true}`}, "realm_emoji")
			var b bytes.Buffer
			if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
				r.fail("%w", err)
			}
			const path = "/api/v1/realm/emoji/test_vote"
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: path, Waits: "upload-custom-emoji", Files: []File{{Name: "vote.png", Type: "image/png", Body: b.String()}}})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/realm/emoji", Waits: "get-custom-emoji"})
			r.Settle()
			q.Read()
			individual.Read()
			r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: path, Waits: "deactivate-custom-emoji"})
			r.Settle()
			q.Read()
			individual.Read()
		},
	})
}
