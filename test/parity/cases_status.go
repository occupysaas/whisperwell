// Adapted from Zulip: zerver/tests/test_user_status.py and zerver/tests/test_upload.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP.

package parity

import (
	"bytes"
	"image"
	"image/png"
	"strings"
)

func init() {
	Cases = append(Cases,
		Case{Area: "people", Name: "status", Shows: "Saying what one is doing, for oneself and as an administrator, and who hears it",
			From:  []string{"test_user_status.py: UserStatusTest"},
			Waits: []string{"update-status", "update-status-for-user", "get-user-status", "register-queue", "get-events", "send-message"},
			Run: func(r *Run) {
				q := r.Queue("Ada", "user_status")
				look := func() {
					r.Send(Request{Who: Key("Ada"), Method: "GET", Path: people + "/{Mei}/status", Waits: "get-user-status"})
				}
				own := func(v Values) {
					r.Send(Request{Who: Key("Mei"), Method: "POST", Path: people + "/me/status", Values: v, Waits: "update-status"})
				}
				other := func(who, id string, v Values) {
					r.Send(Request{Who: Key(who), Method: "POST", Path: people + "/" + id + "/status", Values: v, Waits: "update-status-for-user"})
				}
				look()
				own(Values{"status_text": "  at lunch  ", "emoji_name": "car"})
				look()
				own(Values{"status_text": "back soon"})
				look()
				own(Values{"emoji_name": ""})
				look()
				own(Values{"away": "true"})
				look()
				getState(r, "Ada", "user_status", "user_status", nil)
				own(Values{"away": "false", "status_text": ""})
				look()
				own(Values{"emoji_name": "car", "emoji_code": "1f697", "reaction_type": "unicode_emoji"})
				look()
				// What is refused.
				own(nil)
				own(Values{"status_text": strings.Repeat("é", 61)})
				own(Values{"status_text": strings.Repeat("é", 60)})
				own(Values{"emoji_code": "1f697"})
				own(Values{"emoji_name": "no_such_emoji"})
				own(Values{"emoji_name": "car", "emoji_code": "1f600"})
				own(Values{"emoji_name": "car", "emoji_code": "1f697", "reaction_type": "other"})
				other("Ada", "{Mei}", Values{"status_text": "away on Monday"})
				look()
				other("Ada", "{Mei}", nil)
				other("Noam", "{Mei}", Values{"status_text": "no"})
				other("Ada", "999999999", Values{"status_text": "no"})
				r.Send(Request{Who: Key("Ada"), Method: "GET", Path: people + "/999999999/status", Waits: "get-user-status"})
				r.Settle()
				q.Read()
			}},
		Case{Area: "people", Name: "picture", Shows: "Choosing and removing a picture of oneself, and who hears it",
			From:  []string{"test_upload.py: AvatarTest"},
			Waits: []string{"upload-avatar", "delete-avatar", "register-queue", "get-events", "send-message"},
			Run: func(r *Run) {
				q := r.Queue("Ada", "realm_user")
				var b bytes.Buffer
				if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
					panic(err)
				}
				put := func(files ...File) {
					r.Send(Request{Who: Key("Mei"), Method: "POST", Path: people + "/me/avatar", Files: files, Waits: "upload-avatar"})
				}
				put(File{Name: "me.png", Body: b.String(), Type: "image/png"})
				put()
				put(File{Name: "a.png", Body: b.String(), Type: "image/png"}, File{Name: "b.png", Body: b.String(), Type: "image/png", Field: "second"})
				put(File{Name: "me.png", Body: "not a picture", Type: "image/png"})
				r.Settle()
				q.Read()
				for range 2 {
					r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: people + "/me/avatar", Waits: "delete-avatar"})
				}
				r.Settle()
				q.Read()
			}})
}
