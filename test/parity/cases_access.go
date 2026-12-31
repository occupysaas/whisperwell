// Adapted from Zulip: zerver/tests/test_decorators.py, zerver/tests/test_auth_backends.py,
// zerver/tests/test_message_send.py and zerver/tests/test_event_queue.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import "slices"

// Cases are all of them. Each item adds the cases of its area.
var Cases = slices.Concat(accessCases, peopleCases, groupCases, invitationCases, channelCases, messageCases)

var accessCases = []Case{
	{
		Area: "access", Name: "phone sign-in methods", Shows: "Which sign-in methods a phone sees",
		From: []string{"test_auth_backends.py: FetchAuthBackends"}, Run: phoneMethods,
	},
	{
		Area: "access", Name: "phone without passwords", Shows: "Which sign-in methods a phone sees with passwords off",
		From: []string{"test_auth_backends.py: FetchAuthBackends"}, PasswordsOff: true, Run: phoneMethods,
	},
	{
		Area: "access", Name: "fetch key", Shows: "Sign in with a password and use the key",
		From: []string{"test_auth_backends.py: FetchAPIKeyTest"},
		Run: func(r *Run) {
			fetch(r, "mei@example.com", "wrong")
			fetch(r, "missing@example.com", "wrong")
			fetch(r, "mei", "wrong")
			useKey(r, fetch(r, "mei@example.com", "{password}"))
		},
	},
	{
		Area: "access", Name: "fetch key without passwords", Shows: "A program tries to sign in where passwords are off",
		From: []string{"test_auth_backends.py: FetchAPIKeyTest"}, PasswordsOff: true,
		Run: func(r *Run) { fetch(r, "mei@example.com", "{password}") },
	},
	{
		Area: "access", Name: "key after deactivation", Shows: "What happens to a program's key when an administrator deactivates the account",
		From: []string{"test_users.py: ActivateTest", "test_auth_backends.py: FetchAPIKeyTest"}, Waits: []string{"deactivate-user"},
		Run: func(r *Run) {
			useKey(r, fetch(r, "mei@example.com", "{password}"))
			r.Send(Request{Who: Key("Ada"), Method: "DELETE", Path: people + "/{Mei}", Waits: "deactivate-user"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/users/me"})
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/users/me/api_key/regenerate"})
		},
	},
	{
		Area: "access", Name: "fetch key after deactivation", Shows: "A program tries the right and wrong passwords after the account ends",
		From: []string{"test_users.py: ActivateTest", "test_auth_backends.py: FetchAPIKeyTest"}, Waits: []string{"deactivate-user"},
		Run: func(r *Run) {
			r.Send(Request{Who: Key("Ada"), Method: "DELETE", Path: people + "/{Mei}", Waits: "deactivate-user"})
			fetch(r, "mei@example.com", "wrong")
			fetch(r, "mei@example.com", "{password}")
		},
	},
	{
		Area: "access", Name: "replace key", Shows: "Only the replacement works",
		From: []string{"test_auth_backends.py: FetchAPIKeyTest", "test_decorators.py: TestValidateApiKey"},
		Run: func(r *Run) {
			replacement := r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/users/me/api_key/regenerate"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/users/me"})
			useKey(r, replacement)
		},
	},
	{
		Area: "access", Name: "server settings", Shows: "What the server says about itself, with and without a key",
		From: []string{"test_auth_backends.py: FetchAuthBackends"},
		Run: func(r *Run) {
			const path = "/api/v1/server_settings"
			r.Send(Request{Who: Anyone, Method: "GET", Path: path})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: path})
			r.Send(Request{Who: WrongKey("Mei"), Method: "GET", Path: path})
			r.Send(Request{Who: Anyone, Method: "GET", Path: path, Values: Values{"colour": "green", "client": "Parity"}})
			r.Send(Request{Who: Anyone, Method: "POST", Path: path})
		},
	},
	{
		Area: "access", Name: "keys", Shows: "Requests without a key, and with one that doesn't work",
		From: []string{"test_decorators.py: TestValidateApiKey", "test_decorators.py: RestAPITest"},
		Run: func(r *Run) {
			for _, who := range []Who{
				Anyone, WrongKey("Mei"), MalformedKey("Mei"), ShortKey("Mei"), OthersKey("Mei", "Noam"), Key("Dora"),
				Authorization("Basic"), Authorization("Basic !"), Authorization("Bearer something"),
			} {
				r.Send(Request{Who: who, Method: "GET", Path: "/api/v1/users/me"})
			}
			r.Send(Request{Who: WrongKey("Mei"), Method: "POST", Path: "/api/v1/messages"})
		},
	},
	{
		Area: "access", Name: "sessions", Shows: "A session doesn't work for programs, and a key doesn't work for pages",
		From: []string{"test_decorators.py: RestAPITest"},
		Run: func(r *Run) {
			r.Send(Request{Who: Session("Mei"), Method: "GET", Path: "/api/v1/users/me"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/json/users/me"})
			r.Send(Request{Who: Anyone, Method: "GET", Path: "/json/users/me"})
		},
	},
	{
		Area: "access", Name: "addresses", Shows: "Addresses and methods that don't exist",
		From: []string{"test_decorators.py: RestAPITest"},
		Run: func(r *Run) {
			for _, path := range []string{"/api/v1/nothing", "/json/nothing", "/api/v1/messages/x", "/api/v2/messages"} {
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: path})
			}
			r.Send(Request{Who: Key("Mei"), Method: "PUT", Path: "/api/v1/messages"})
			r.Send(Request{Who: Anyone, Method: "PUT", Path: "/api/v1/messages"})
			r.Send(Request{Who: Anyone, Method: "OPTIONS", Path: "/api/v1/messages"})
		},
	},
	{
		Area: "access", Name: "wrong values", Shows: "Values that are missing or have the wrong type",
		From: []string{"test_message_send.py: MessagePOSTTest"}, Waits: []string{"send-message", "get-messages"},
		Run: func(r *Run) {
			for _, values := range []Values{
				{"type": "direct", "to": "[{{Noam}}]"},
				{"type": "letter", "to": "[{{Noam}}]", "content": "Hello"},
			} {
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/messages", Values: values, Waits: "send-message"})
			}
			for _, values := range []Values{
				{"num_before": "many", "num_after": "0", "anchor": "newest"},
				{"num_before": "true", "num_after": "0", "anchor": "newest"},
				{"num_before": "1.0", "num_after": "0", "anchor": "newest"},
				{"num_before": "1", "num_after": "0", "anchor": "newest", "narrow": "{}"},
				{"num_before": "1", "num_after": "0", "anchor": "newest", "apply_markdown": "yes"},
			} {
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/messages", Values: values, Waits: "get-messages"})
			}
		},
	},
	{
		Area: "events", Name: "direct message", Shows: "A direct message arrives at the two people it's between, and at nobody else, the owner included",
		From: []string{"test_event_queue.py: EventQueueTest"}, Waits: []string{"register-queue", "send-message", "get-events"},
		Run: func(r *Run) {
			queues := map[string]*Queue{}
			for _, name := range []string{"Ada", "Ines", "Mei", "Noam", "Gus"} {
				queues[name] = r.Queue(name, "message")
			}
			for _, m := range []struct{ to, name, text string }{
				{"Noam", "the question", "Lunch at **noon**?"}, {"Ines", "the other", "Not today"},
			} {
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/messages", Waits: "send-message",
					Values: Values{"type": "direct", "to": "[{{" + m.to + "}}]", "content": m.text}}).Name("message", "id", m.name)
			}
			r.Settle()
			// The one who sends and the one who gets it see the same conversation, and
			// the two conversations aren't the same.
			mei := queues["Mei"].Read()
			mei.Name("conversation", "events[0].message.recipient_id", "Mei and Noam")
			mei.Name("conversation", "events[1].message.recipient_id", "Mei and Ines")
			for _, name := range []string{"Noam", "Ines", "Ada", "Gus"} {
				queues[name].Read()
			}
		},
	},
}

func phoneMethods(r *Run) {
	r.Send(Request{
		Who: Anyone, Method: "GET", Path: "/api/v1/server_settings",
		Values: Values{"client": "ZulipMobile"},
		Only:   []string{"authentication_methods", "external_authentication_methods", "email_auth_enabled"},
	})
}

func fetch(r *Run, email, password string) Answer {
	return r.Send(Request{Who: Anyone, Method: "POST", Path: "/api/v1/fetch_api_key", Values: Values{"username": email, "password": password}})
}

func useKey(r *Run, answer Answer) {
	a := r.account("Mei")
	body, _ := answer.body.(map[string]any)
	a.Key, _ = body["api_key"].(string)
	if a.Key == "" {
		r.fail("no API key in %v", answer.body)
	}
	r.org.Accounts["Mei"] = a
	r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/users/me"})
}
