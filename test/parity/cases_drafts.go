// Adapted from Zulip: zerver/tests/test_drafts.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP cases.

package parity

import "fmt"

func init() {
	const path = "/api/v1/drafts"
	waits := []string{"create-channel", "send-message", "get-drafts", "create-drafts", "edit-draft", "delete-draft", "update-settings", "register-queue", "get-events"}
	save := func(r *Run, who, drafts string) Answer {
		return r.Send(Request{Who: Key(who), Method: "POST", Path: path, Values: Values{"drafts": drafts}, Waits: "create-drafts"})
	}
	change := func(r *Run, who, name, draft string) {
		r.Send(Request{Who: Key(who), Method: "PATCH", Path: path + "/{" + name + "}", Values: Values{"draft": draft}, Waits: "edit-draft"})
	}
	remove := func(r *Run, who, name string) {
		r.Send(Request{Who: Key(who), Method: "DELETE", Path: path + "/{" + name + "}", Waits: "delete-draft"})
	}
	list := func(r *Run, who string) {
		r.Send(Request{Who: Key(who), Method: "GET", Path: path, Waits: "get-drafts"})
	}
	Cases = append(Cases, Case{
		Area: "drafts", Name: "everywhere", Shows: "Saving drafts, changing and deleting them, with the events",
		From:  []string{"test_drafts.py: DraftCreationTests, DraftEditTests, DraftDeleteTests, DraftFetchTest"},
		Waits: waits,
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			q := r.Queue("Mei", "drafts")
			heard := func() {
				r.Settle()
				q.Read()
			}
			all := save(r, "Mei", `[{"type":"stream","to":[{{Tea}}],"topic":"Plan","content":"Hello **all**\n\n","timestamp":2000},`+
				`{"type":"private","to":[{{Ada}}],"topic":"Ignored","content":"Hello","timestamp":1000.75},`+
				`{"type":"","to":[],"topic":"Ignored","content":"Where?","timestamp":3000}]`)
			for i, name := range []string{"first", "second", "third"} {
				all.Name("draft", fmt.Sprintf("ids[%d]", i), name)
			}
			heard()
			list(r, "Mei")
			list(r, "Ada")
			getState(r, "Mei", "drafts", "drafts", nil)
			save(r, "Mei", `[{"type":"private","to":[{{Mei}}],"topic":"","content":"To me"}]`).Name("draft", "ids[0]", "fourth")
			heard()
			save(r, "Mei", `[{"type":"private","to":[{{Mei}},{{Ada}},{{Ada}}],"topic":"","content":"With me","timestamp":4000}]`).Name("draft", "ids[0]", "fifth")
			heard()
			save(r, "Mei", `[]`)
			change(r, "Mei", "first", `{"type":"private","to":[],"topic":"","content":"To nobody","timestamp":5000}`)
			heard()
			change(r, "Mei", "first", `{"type":"stream","to":[{{Tea}}],"topic":"","content":"No topic","timestamp":5000}`)
			heard()
			remove(r, "Mei", "second")
			heard()
			list(r, "Mei")
		},
	}, Case{
		Area: "drafts", Name: "wrongly", Shows: "What is refused, and what turning drafts off does",
		From:  []string{"test_drafts.py: DraftCreationTests, DraftEditTests, DraftDeleteTests"},
		Waits: waits,
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"invite_only": "true"})
			for _, one := range []string{
				`{"type":"stream","to":[],"topic":"Plan","content":"x","timestamp":1000}`, `{"type":"stream","to":[{{Tea}}],"topic":"Plan","content":"x","timestamp":1000}`,
				`{"type":"stream","to":[999999999],"topic":"Plan","content":"x","timestamp":1000}`, `{"type":"private","to":[999999999],"topic":"","content":"x","timestamp":1000}`,
				`{"type":"","to":[],"topic":"","content":" ","timestamp":1000}`, `{"type":"","to":[],"topic":"","content":"a\u0000b","timestamp":1000}`,
				`{"type":"","to":[],"topic":"","content":"x","timestamp":-10.5}`, `{"type":"odd","to":[],"topic":"","content":"x","timestamp":1000}`,
				`{"type":"","to":[],"topic":"","content":"x","timestamp":1000,"more":1}`, `{"type":"","to":[],"topic":""}`, `{"type":"","to":"x","topic":"","content":"x"}`,
			} {
				save(r, "Mei", "["+one+"]")
			}
			save(r, "Mei", `{}`)
			save(r, "Mei", `[{"type":"","to":[],"topic":"","content":"x","timestamp":1000}]`).Name("draft", "ids[0]", "one")
			change(r, "Mei", "one", `{"type":"stream","to":[],"topic":"Plan","content":"x","timestamp":1000}`)
			change(r, "Ada", "one", `{"type":"","to":[],"topic":"","content":"y","timestamp":1000}`)
			remove(r, "Ada", "one")
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: "/api/v1/settings", Values: Values{"enable_drafts_synchronization": "false"}, Waits: "update-settings"})
			list(r, "Mei")
			save(r, "Mei", `[]`)
			change(r, "Mei", "one", `{"type":"","to":[],"topic":"","content":"y","timestamp":1000}`)
			remove(r, "Mei", "one")
			r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: "/api/v1/settings", Values: Values{"enable_drafts_synchronization": "true"}, Waits: "update-settings"})
			list(r, "Mei")
		},
	})
}
