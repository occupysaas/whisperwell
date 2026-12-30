// Adapted from Zulip: zerver/tests/test_settings.py, zerver/tests/test_realm.py
// and zerver/tests/test_muted_users.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP.

package parity

func init() {
	Cases = append(Cases,
		Case{Area: "settings", Name: "preferences", Shows: "Settings, defaults, and changes for another person",
			From:  []string{"test_settings.py: ChangeSettingsTest", "test_realm.py: RealmAPITest"},
			Waits: []string{"register-queue", "get-events", "send-message", "update-settings", "update-realm-user-settings-defaults"},
			Run: func(r *Run) {
				q := r.Queue("Mei", "user_settings", "realm_user_settings_defaults")
				patch := func(who string, v Values) {
					r.Send(Request{Who: Key(who), Method: "PATCH", Path: "/api/v1/settings", Values: v, Waits: "update-settings"})
				}
				patch("Mei", Values{"color_scheme": "2"})
				patch("Mei", Values{"notification_sound": "bad", "color_scheme": "1"})
				targets := `{"user_ids":[{{Mei}}],"skip_if_already_edited":true}`
				patch("Ada", Values{"target_users": targets, "color_scheme": "3", "web_font_size_px": "18"})
				patch("Ada", Values{"target_users": targets, "presence_enabled": "false"})
				for _, who := range []string{"Mei", "Ada"} {
					r.Send(Request{Who: Key(who), Method: "PATCH", Path: "/api/v1/realm/user_settings_defaults", Values: Values{"color_scheme": "3"}, Waits: "update-realm-user-settings-defaults"})
				}
				for _, kind := range []string{"user_settings", "realm_user_settings_defaults"} {
					getState(r, "Mei", kind, kind, nil)
				}
				r.Settle()
				q.Read()
			}},
		Case{Area: "settings", Name: "muting", Shows: "Only the person muting hears about it",
			From:  []string{"test_muted_users.py: MutedUsersTests"},
			Waits: []string{"register-queue", "get-events", "send-message", "mute-user", "unmute-user"},
			Run: func(r *Run) {
				mine, other := r.Queue("Mei", "muted_users"), r.Queue("Ada", "muted_users")
				for _, id := range []string{"Mei", "Ada", "Ada"} {
					r.Send(Request{Who: Key("Mei"), Method: "POST", Path: people + "/me/muted_users/{" + id + "}", Waits: "mute-user"})
				}
				getState(r, "Mei", "muted_users", "muted_users", nil)
				getState(r, "Ada", "muted_users", "muted_users", nil)
				for range 2 {
					r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: people + "/me/muted_users/{Ada}", Waits: "unmute-user"})
				}
				r.Settle()
				mine.Read()
				other.Read()
			}})
}
