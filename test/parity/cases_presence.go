// Adapted from Zulip: zerver/tests/test_presence.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP.

package parity

import "fmt"

func init() {
	Cases = append(Cases,
		Case{Area: "presence", Name: "reports", Shows: "Reports, history, one person and the whole organization",
			From:  []string{"test_presence.py: UserPresenceTests", "test_presence.py: SingleUserPresenceTests", "test_presence.py: GetRealmStatusesTest"},
			Waits: []string{"update-presence", "get-user-presence", "get-presence", "register-queue"},
			Run: func(r *Run) {
				report := func(v Values) Answer {
					return r.Send(Request{Who: Key("Mei"), Method: "POST", Path: people + "/me/presence", Values: v, Waits: "update-presence"})
				}
				report(Values{"status": "away"})
				report(Values{"status": "idle", "ping_only": "true"})
				a := report(Values{"status": "active", "last_update_id": "-1"})
				if last, ok := lookup(a.body, "presence_last_update_id"); ok {
					report(Values{"status": "active", "last_update_id": fmt.Sprint(last)})
				}
				report(Values{"status": "active", "history_limit_days": "0"})
				for _, id := range []string{"{Mei}", "999999999"} {
					r.Send(Request{Who: Key("Ada"), Method: "GET", Path: people + "/" + id + "/presence", Waits: "get-user-presence"})
				}
				r.Send(Request{Who: Key("Ada"), Method: "GET", Path: "/api/v1/realm/presence", Waits: "get-presence"})
				getState(r, "Ada", "presence", "presences", Values{"slim_presence": "true"})
				getState(r, "Ada", "presence", "presences", Values{"presence_history_limit_days": "0"})
			}},
		Case{Area: "presence", Name: "online", Shows: "Coming online in both event formats",
			From:  []string{"test_presence.py: UserPresenceTests"},
			Waits: []string{"register-queue", "get-events", "send-message", "update-presence"},
			Run: func(r *Run) {
				old := r.Queue("Ada", "presence")
				modern := r.QueueWith("Mei", Values{"client_capabilities": `{"notification_settings_null":true,"simplified_presence_events":true}`}, "presence")
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: people + "/me/presence", Values: Values{"status": "active", "ping_only": "true"}, Waits: "update-presence"})
				r.Settle()
				old.Read()
				modern.Read()
			}})
}
