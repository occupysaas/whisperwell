// Adapted from Zulip: zerver/tests/test_realm_export.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP, and no export is made.

package parity

func init() {
	Cases = append(Cases,
		Case{Area: "exports", Name: "consent", Shows: "Who may export, and who agreed that their private messages are exported",
			From:  []string{"test_realm_export.py: RealmExportTest"},
			Waits: []string{"register-queue", "get-events", "send-message", "update-settings", "export-realm", "get-realm-exports", "delete-realm-export", "get-realm-export-consents"},
			Run: func(r *Run) {
				q := r.Queue("Ada", "realm_export", "realm_export_consent")
				const path = "/api/v1/export/realm"
				for _, who := range []string{"Mei", "Ada"} {
					r.Send(Request{Who: Key(who), Method: "GET", Path: path, Waits: "get-realm-exports"})
					r.Send(Request{Who: Key(who), Method: "GET", Path: path + "/consents", Waits: "get-realm-export-consents"})
					r.Send(Request{Who: Key(who), Method: "DELETE", Path: path + "/999999", Waits: "delete-realm-export"})
				}
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: path, Waits: "export-realm"})
				r.Send(Request{Who: Key("Ada"), Method: "POST", Path: path, Values: Values{"export_type": "full_without_consent"}, Waits: "export-realm"})
				r.Send(Request{Who: Key("Ada"), Method: "POST", Path: path, Values: Values{"export_type": "everything"}, Waits: "export-realm"})
				for _, value := range []string{"true", "true", "false"} {
					r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: "/api/v1/settings", Values: Values{"allow_private_data_export": value}, Waits: "update-settings"})
				}
				r.Send(Request{Who: Key("Ada"), Method: "GET", Path: path + "/consents", Waits: "get-realm-export-consents"})
				r.Settle()
				q.Read()
			}})
}
