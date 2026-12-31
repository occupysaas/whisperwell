// Adapted from Zulip: zerver/tests/test_realm_linkifiers.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: checked over HTTP.

package parity

func init() {
	Cases = append(Cases, Case{
		Area: "messages", Name: "linkifiers", Shows: "Linkifier order, state, events, saved bodies and current topic links",
		From:  []string{"test_realm_linkifiers.py: linkifiers"},
		Waits: []string{"get-linkifiers", "add-linkifier", "update-linkifier", "remove-linkifier", "reorder-linkifiers", "register-queue", "get-events", "render-message", "create-channel", "send-message", "get-message"},
		Run: func(r *Run) {
			makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
			call := func(who, method, path, id string, v Values) Answer {
				return r.Send(Request{Who: Key(who), Method: method, Path: "/api/v1/realm/" + path, Values: v, Waits: id})
			}
			v := Values{"pattern": `T-(?P<n>\d+)`, "url_template": "https://example.com/{n}", "example_input": "T-12", "reverse_template": "T-{n}"}
			call("Mei", "POST", "filters", "add-linkifier", v)
			call("Ada", "POST", "filters", "add-linkifier", Values{"pattern": v["pattern"], "url_template": "https://example.com/{wrong}"})
			call("Ada", "DELETE", "filters/999999999", "remove-linkifier", nil)
			q := r.Queue("Mei", "realm_linkifiers", "realm_filters", "message")
			call("Ada", "POST", "filters", "add-linkifier", v).Name("linkifier", "id", "ticket")
			r.Settle()
			q.Read()
			call("Ada", "POST", "filters", "add-linkifier", Values{"pattern": "T-12", "url_template": "https://example.com/special"}).Name("linkifier", "id", "special")
			for _, order := range []string{"[{{ticket}}]", "[{{ticket}},{{ticket}}]", "[{{special}},{{ticket}}]"} {
				call("Ada", "PATCH", "linkifiers", "reorder-linkifiers", Values{"ordered_linkifier_ids": order})
			}
			call("Mei", "GET", "linkifiers", "get-linkifiers", nil)
			r.QueueWith("Mei", Values{"fetch_event_types": `["realm_linkifiers","realm_filters"]`}, "realm_linkifiers")
			const body = "T-12 and T-13"
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: messages + "/render", Values: Values{"content": body}, Waits: "render-message"})
			post(r, "Mei", "Tea", "T-12 https://example.com", body)
			r.Settle()
			q.Read()
			call("Ada", "PATCH", "filters/"+place("ticket"), "update-linkifier", Values{"pattern": v["pattern"], "url_template": "https://example.com/new/{n}"})
			call("Ada", "DELETE", "filters/"+place("special"), "remove-linkifier", nil)
			getMessage(r, "Mei", body, nil)
			getMessage(r, "Mei", body, Values{"apply_markdown": "false"})
			call("Ada", "DELETE", "filters/"+place("ticket"), "remove-linkifier", nil)
		}})
}
