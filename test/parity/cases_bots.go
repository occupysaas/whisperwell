// Adapted from Zulip: zerver/tests/test_bots.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP.

package parity

import "maps"

func init() {
	const bots = "/api/v1/bots"
	waits := []string{"get-bots", "create-bot", "update-bot", "deactivate-bot", "get-bot-api-key", "regenerate-bot-api-key", "get-user", "get-own-user",
		"create-channel", "update-user", "reactivate-user", "register-queue", "get-events", "send-message", "get-messages"}
	create := func(r *Run, who string, v Values) Answer {
		return r.Send(Request{Who: Key(who), Method: "POST", Path: bots, Values: v, Waits: "create-bot"})
	}
	change := func(r *Run, who, bot string, v Values) Answer {
		return r.Send(Request{Who: Key(who), Method: "PATCH", Path: bots + "/" + place(bot), Values: v, Waits: "update-bot"})
	}
	list := func(r *Run, who string) Answer {
		return r.Send(Request{Who: Key(who), Method: "GET", Path: bots, Waits: "get-bots"})
	}
	channel := func(r *Run, who, name string, private bool) {
		v := Values{"name": name, "subscribers": "[]"}
		if private {
			v["subscribers"] = "[{{" + who + "}}]"
			v["invite_only"] = "true"
		}
		r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/channels/create", Values: v, Waits: "create-channel"}).Name("channel", "id", name)
	}
	Cases = append(Cases,
		Case{Area: "bots", Name: "make and change", Shows: "Making bots, what is refused, changing them, and who hears about it",
			From:  []string{"test_bots.py: BotTest.test_add_bot", "test_bots.py: BotTest.test_patch_bot_full_name", "test_bots.py: BotTest.test_patch_bot_to_stream"},
			Waits: waits,
			Run: func(r *Run) {
				channel(r, "Ada", "Tools", false)
				channel(r, "Ada", "Quiet", true)
				ada, mei := r.Queue("Ada", "realm_bot"), r.Queue("Mei", "realm_bot")
				create(r, "Mei", Values{"short_name": " build ", "full_name": " Build "}).Name("person", "user_id", "Build")
				create(r, "Ada", Values{"short_name": "deploy", "full_name": "Deploy", "bot_type": "2", "default_sending_stream": "tools", "default_events_register_stream": "Quiet", "default_all_public_streams": "true"}).Name("person", "user_id", "Deploy")
				list(r, "Mei")
				list(r, "Noam")
				r.Send(Request{Who: Key("Noam"), Method: "GET", Path: people + "/" + place("Build"), Waits: "get-user"})
				for _, v := range []Values{
					{"short_name": "x"}, {"full_name": "X"}, {"short_name": " ", "full_name": "X"}, {"short_name": "a b", "full_name": "X"},
					{"short_name": "x", "full_name": " "}, {"short_name": "x", "full_name": "*"}, {"short_name": "build", "full_name": "X"}, {"short_name": "x", "full_name": "Build"},
					{"short_name": "x", "full_name": "Mei Tanaka"}, {"short_name": "x", "full_name": "X", "bot_type": "7"}, {"short_name": "x", "full_name": "X", "bot_type": "a"},
					{"short_name": "x", "full_name": "X", "default_sending_stream": "Quiet"}, {"short_name": "x", "full_name": "X", "default_sending_stream": "None"},
				} {
					create(r, "Mei", v)
				}
				create(r, "Gus", Values{"short_name": "x", "full_name": "X"})
				change(r, "Mei", "Build", Values{"full_name": "Builder"})
				change(r, "Mei", "Build", Values{"short_name": "builder", "full_name": "Builder"})
				change(r, "Mei", "Build", Values{"default_sending_stream": "Tools"})
				change(r, "Mei", "Build", Values{"default_sending_stream": "", "default_events_register_stream": "Tools", "default_all_public_streams": "true"})
				change(r, "Ada", "Build", Values{"role": "300"})
				for _, v := range []Values{{"full_name": " "}, {"full_name": "Deploy"}, {"short_name": "deploy"}, {"short_name": " "}, {"role": "200"}, {"role": "100"}, {"role": "5"},
					{"bot_owner_id": "999999999"}, {"default_sending_stream": "Quiet"}, {}} {
					change(r, "Mei", "Build", v)
				}
				change(r, "Noam", "Build", Values{"full_name": "Mine"})
				change(r, "Ada", "Mei", Values{"full_name": "Mine"})
				change(r, "Gus", "Build", Values{"full_name": "Mine"})
				r.Settle()
				ada.Read()
				mei.Read()
			}},
		Case{Area: "bots", Name: "another server", Shows: "A bot that answers from another server: what it needs, its address, and who hears about it",
			From:  []string{"test_bots.py: BotTest.test_create_outgoing_webhook_bot", "test_bots.py: BotTest.test_patch_outgoing_webhook_bot", "test_bots.py: BotTest.test_outgoing_webhook_invalid_interface"},
			Waits: waits,
			Run: func(r *Run) {
				ada, mei := r.Queue("Ada", "realm_bot"), r.Queue("Mei", "realm_bot")
				with := func(more Values) Values {
					v := Values{"short_name": "ask", "full_name": "Ask", "bot_type": "3"}
					maps.Copy(v, more)
					return v
				}
				const address = `"https://tools.example.com/hook?a=b"`
				for _, v := range []Values{{"payload_url": `"tools"`}, {"payload_url": `""`},
					{"payload_url": address, "interface_type": "3"}, {"payload_url": address, "interface_type": "a"}} {
					create(r, "Mei", with(v))
				}
				create(r, "Mei", with(Values{"payload_url": address})).Name("person", "user_id", "Ask")
				create(r, "Mei", Values{"short_name": "slack", "full_name": "Slack", "bot_type": "3", "payload_url": address, "interface_type": "2"}).Name("person", "user_id", "Slack")
				list(r, "Mei")
				r.Send(Request{Who: Key("Noam"), Method: "GET", Path: people + "/" + place("Ask"), Waits: "get-user"})
				change(r, "Mei", "Ask", Values{"service_payload_url": `"https://tools.example.com/else"`, "service_interface": "2"})
				change(r, "Mei", "Ask", Values{"service_payload_url": `"https://tools.example.com/else"`})
				change(r, "Mei", "Ask", Values{"service_interface": "2"})
				change(r, "Mei", "Ask", Values{"full_name": "Asker"})
				for _, v := range []Values{{"service_payload_url": `"tools"`}, {"service_payload_url": address, "service_interface": "3"}} {
					change(r, "Mei", "Ask", v)
				}
				change(r, "Noam", "Ask", Values{"service_payload_url": address})
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/register", Values: Values{"event_types": `["realm_bot"]`}, Waits: "register-queue"})
				r.Settle()
				ada.Read()
				mei.Read()
			}},
		Case{Area: "bots", Name: "owners and keys", Shows: "A bot gets another owner and another key, and is turned off and on",
			From:  []string{"test_bots.py: BotTest.test_patch_bot_owner", "test_bots.py: BotTest.test_deactivate_bot", "test_users.py: ActivateTest"},
			Waits: waits,
			Run: func(r *Run) {
				ada, mei, noam := r.Queue("Ada", "realm_bot", "realm_user"), r.Queue("Mei", "realm_bot"), r.Queue("Noam", "realm_bot")
				create(r, "Mei", Values{"short_name": "build", "full_name": "Build"}).Name("person", "user_id", "Build")
				r.Settle()
				ada.Read()
				for _, who := range []string{"999999999", "{{Dora}}", "{{Build}}"} {
					change(r, "Ada", "Build", Values{"bot_owner_id": who})
				}
				change(r, "Mei", "Build", Values{"bot_owner_id": "{{Noam}}"})
				change(r, "Ada", "Build", Values{"bot_owner_id": "{{Noam}}"})
				key := func(who, method, path string) {
					waits := map[string]string{"GET": "get-bot-api-key", "POST": "regenerate-bot-api-key"}[method]
					r.Send(Request{Who: Key(who), Method: method, Path: bots + "/" + place("Build") + path, Waits: waits})
				}
				key("Noam", "GET", "/api_key")
				key("Mei", "GET", "/api_key")
				key("Noam", "POST", "/api_key/regenerate")
				key("Mei", "POST", "/api_key/regenerate")
				key("Gus", "POST", "/api_key/regenerate")
				r.Settle()
				ada.Read()
				off := func(who, bot string) {
					r.Send(Request{Who: Key(who), Method: "DELETE", Path: bots + "/" + place(bot), Waits: "deactivate-bot"})
				}
				on := func(who string) {
					r.Send(Request{Who: Key(who), Method: "POST", Path: people + "/" + place("Build") + "/reactivate", Waits: "reactivate-user"})
				}
				off("Mei", "Build")
				off("Ada", "Mei")
				off("Noam", "Build")
				list(r, "Noam")
				create(r, "Mei", Values{"short_name": "other", "full_name": "Build"}).Name("person", "user_id", "Other")
				r.Settle()
				ada.Read()
				on("Noam")
				off("Mei", "Other")
				on("Noam")
				r.Settle()
				ada.Read()
				mei.Read()
				noam.Read()
			}},
		Case{Area: "bots", Name: "webhook bot", Shows: "The key of a bot for incoming webhooks only sends messages, also without naming a channel",
			From:  []string{"test_decorators.py: TestValidateApiKey.test_validate_api_key_if_profile_is_incoming_webhook_and_is_webhook_endpoint", "test_message_send.py: MessagePOSTTest"},
			Waits: waits,
			Run: func(r *Run) {
				channel(r, "Ada", "Tools", false)
				made := create(r, "Mei", Values{"short_name": "hook", "full_name": "Hook", "bot_type": "2", "default_sending_stream": "Tools"})
				made.Name("person", "user_id", "Hook")
				made.Account("Hook", list(r, "Mei"), "bots[0].username")
				say := func(v Values) Answer {
					return r.Send(Request{Who: Key("Hook"), Method: "POST", Path: "/api/v1/messages", Values: v, Waits: "send-message"})
				}
				say(Values{"type": "stream", "to": "Tools", "topic": "x", "content": "one"}).Name("message", "id", "one")
				say(Values{"type": "stream", "topic": "x", "content": "two"}).Name("message", "id", "two")
				r.Send(Request{Who: Key("Hook"), Method: "GET", Path: people + "/me", Waits: "get-own-user"})
				r.Send(Request{Who: Key("Hook"), Method: "GET", Path: "/api/v1/messages", Values: Values{"anchor": "newest", "num_before": "1", "num_after": "0"}, Waits: "get-messages"})
				r.Send(Request{Who: Key("Hook"), Method: "GET", Path: bots, Waits: "get-bots"})
			}},
	)
}
