// Adapted from Zulip: zerver/tests/test_subs.py, zerver/tests/test_channel_access.py
// and zerver/tests/test_channel_creation.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import (
	"maps"
	"strings"
)

const (
	streams       = "/api/v1/streams"
	subscriptions = people + "/me/subscriptions"
)

func tryChannel(r *Run, who, name string, more Values) Answer {
	values := Values{"name": name, "subscribers": "[]"}
	maps.Copy(values, more)
	return r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/channels/create", Values: values, Waits: "create-channel"})
}

func makeChannel(r *Run, who, name string, more Values) {
	tryChannel(r, who, name, more).Name("channel", "id", name)
}

func getChannel(r *Run, who, name string) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: streams + "/{" + name + "}", Waits: "get-stream-by-id"})
}

func getChannels(r *Run, who string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: streams, Values: values, Waits: "get-streams"})
}

// nameGeneral lets a case use the channel and the groups that are always there.
func nameGeneral(r *Run) {
	nameSystemGroups(r)
	_, answer := r.ask(Request{Who: Key("Ada"), Method: "GET", Path: streams, Waits: "get-streams"})
	answer.Name("channel", "streams[0].stream_id", "general")
}

// join sends channels as JSON objects without their brackets.
func join(r *Run, who, channels string, more Values) Answer {
	values := Values{"subscriptions": "[" + channels + "]"}
	maps.Copy(values, more)
	return r.Send(Request{Who: Key(who), Method: "POST", Path: subscriptions, Values: values, Waits: "subscribe"})
}

func leave(r *Run, who, channels string, more Values) {
	values := Values{"subscriptions": "[" + channels + "]"}
	maps.Copy(values, more)
	r.Send(Request{Who: Key(who), Method: "DELETE", Path: subscriptions, Values: values, Waits: "unsubscribe"})
}

func getMine(r *Run, who string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: subscriptions, Values: values, Waits: "get-subscriptions"})
}

func getPeopleIn(r *Run, who, channel string) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: streams + "/{" + channel + "}/members", Waits: "get-subscribers"})
}

func only(who string) string {
	return `{"direct_members": [{{` + who + `}}], "direct_subgroups": []}`
}

var channelCases = []Case{
	{
		Area: "channels", Name: "create", Shows: "New channels with every kind of value, and what they look like",
		From:  []string{"test_channel_creation.py: TestCreateStreams.test_create_channel", "test_subs.py: SubscriptionAPITest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "get-stream-by-id"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Mei", "Lunch", Values{"description": "Where\nto eat", "subscribers": "[{{Mei}}, {{Noam}}, {{Mei}}]"})
			getChannel(r, "Noam", "Lunch")
			makeChannel(r, "Mei", " Secret ", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_subscribe_group": only("Noam")})
			getChannel(r, "Mei", " Secret ")
			makeChannel(r, "Mei", "Shared", Values{"invite_only": "true", "history_public_to_subscribers": "true", "can_create_topic_group": "{{role:members}}"})
			getChannel(r, "Ada", "Shared")
			makeChannel(r, "Mei", "Public", Values{"history_public_to_subscribers": "false", "topics_policy": `"disable_empty_topic"`})
			getChannel(r, "Gus", "Public")
			getChannel(r, "Mei", "Public")
			makeChannel(r, "Ada", "News", Values{"can_send_message_group": "{{role:administrators}}", "default_push_notifications": "true", "is_default_stream": "true", "message_retention_days": `"realm_default"`})
			getChannel(r, "Mei", "News")
			makeChannel(r, "Ada", "Moderated", Values{"can_send_message_group": `{"direct_members": [], "direct_subgroups": [{{role:moderators}}]}`, "can_delete_any_message_group": "{{role:moderators}}"})
			getChannel(r, "Mei", "Moderated")
		},
	},
	{
		Area: "channels", Name: "create wrongly", Shows: "Channels that can't be made, and by whom",
		From:  []string{"test_channel_creation.py: TestCreateStreams", "test_subs.py: SubscriptionAPITest.test_user_settings_for_creating_streams"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel"},
		Run: func(r *Run) {
			nameGeneral(r)
			for _, name := range []string{"general", "GENERAL", "", "  ", strings.Repeat("é", 61), "a\nb"} {
				tryChannel(r, "Mei", name, nil)
			}
			makeChannel(r, "Mei", "a\u200db", nil)
			for _, more := range []Values{
				{"is_default_stream": "true"}, {"default_push_notifications": "true"}, {"is_web_public": "true"},
				{"message_retention_days": "30"}, {"message_retention_days": "0"}, {"message_retention_days": `"soon"`},
				{"folder_id": "999999999"}, {"topics_policy": `"never"`}, {"description": strings.Repeat("d", 1025)},
				{"can_subscribe_group": "{{role:everyone}}"}, {"can_send_message_group": "{{role:internet}}"}, {"can_send_message_group": "999999999"},
				{"can_delete_any_message_group": "{{role:members}}"}, {"can_delete_own_message_group": "{{role:nobody}}", "subscribers": "[999999999]"},
				{"invite_only": "true", "can_create_topic_group": "{{role:members}}"},
				{"subscribers": "[{{Dora}}]"}, {"subscribers": `["mei@example.com"]`}, {"subscribers": "{{Mei}}"},
			} {
				tryChannel(r, "Mei", "Wrong", more)
			}
			tryChannel(r, "Ada", "Wrong", Values{"is_default_stream": "true", "invite_only": "true"})
			tryChannel(r, "Ada", "Wrong", Values{"is_web_public": "true"})
			tryChannel(r, "Gus", "Wrong", nil)
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/channels/create", Values: Values{"name": "Wrong"}, Waits: "create-channel"})
			getChannels(r, "Ada", Values{"include_all": "true"})
		},
	},
	{
		Area: "channels", Name: "who sees a channel", Shows: "Public and private channels, as each kind of person",
		From:  []string{"test_channel_access.py: AccessStreamTest", "test_subs.py: GetStreamsTest", "test_subs.py: GetSubscribersTest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "get-stream-by-id", "get-subscribers", "get-stream-id", "get-user-channels", "get-subscription-status"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", Values{"subscribers": "[{{Mei}}]"})
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_administer_channel_group": only("Ada")})
			makeChannel(r, "Ada", "Joinable", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_subscribe_group": only("Noam"), "can_administer_channel_group": only("Ada")})
			makeChannel(r, "Ada", "Managed", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_administer_channel_group": only("Noam")})
			makeChannel(r, "Ada", "For guests", Values{"invite_only": "true", "subscribers": "[{{Mei}}, {{Gus}}]", "can_subscribe_group": only("Gus")})
			for _, who := range []string{"Ines", "Mei", "Noam", "Gus"} {
				for _, channel := range []string{"Public", "Private", "Joinable", "Managed", "For guests"} {
					getChannel(r, who, channel)
					getPeopleIn(r, who, channel)
					r.Send(Request{Who: Key(who), Method: "GET", Path: "/api/v1/get_stream_id", Values: Values{"stream": channel}, Waits: "get-stream-id"})
					r.Send(Request{Who: Key(who), Method: "GET", Path: people + "/{Mei}/subscriptions/{" + channel + "}", Waits: "get-subscription-status"})
				}
				getChannels(r, who, nil)
				getChannels(r, who, Values{"include_all": "true", "include_default": "true"})
				getChannels(r, who, Values{"include_can_access_content": "true", "include_subscribed": "false", "include_public": "false"})
				getChannels(r, who, Values{"include_public": "false"})
				getChannels(r, who, Values{"include_public": "false", "include_subscribed": "false"})
				getChannels(r, who, Values{"include_subscribed": "false", "include_web_public": "true"})
				r.Send(Request{Who: Key(who), Method: "GET", Path: people + "/{Mei}/channels", Waits: "get-user-channels"})
			}
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/{Dora}/channels", Waits: "get-user-channels"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/999999999/channels", Waits: "get-user-channels"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/{Dora}/subscriptions/{Public}", Waits: "get-subscription-status"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: streams + "/999999999", Waits: "get-stream-by-id"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/get_stream_id", Values: Values{"stream": " PUBLIC "}, Waits: "get-stream-id"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/get_stream_id", Waits: "get-stream-id"})
		},
	},
	{
		Area: "channels", Name: "join and leave", Shows: "Joining, making a channel by joining it, colors, leaving and coming back",
		From:  []string{"test_subs.py: SubscriptionAPITest", "test_subs.py: SubscriptionPropertiesTest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "subscribe", "get-subscriptions", "unsubscribe", "get-stream-id"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", nil)
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true"})
			join(r, "Mei", `{"name": "Public"}, {"name": "public"}, {"name": "general"}`, nil)
			getMine(r, "Mei", nil)
			leave(r, "Mei", `"Public", "general"`, nil)
			leave(r, "Mei", `"PUBLIC"`, Values{"send_messages_to_removed_subscribers": "false"})
			join(r, "Mei", `{"name": "Public", "color": "#123456"}`, Values{"send_new_subscription_messages": "false"})
			getMine(r, "Mei", nil)
			for _, wrong := range []string{`{"name": ""}`, `{"name": "Public", "color": "red"}`, `{"name": "` + strings.Repeat("n", 61) + `"}`, `{"title": "Public"}`, `"Public"`, `{"name": "Private"}`, `{"name": "Private"}, {"name": "New"}`} {
				join(r, "Mei", wrong, nil)
			}
			join(r, "Mei", `{"name": "Private"}, {"name": "Public"}`, Values{"authorization_errors_fatal": "false"})
			join(r, "Mei", `{"name": "Mine", "description": "Only me"}`, Values{"invite_only": "true", "can_remove_subscribers_group": only("Mei")})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/get_stream_id", Values: Values{"stream": "Mine"}, Waits: "get-stream-id"}).Name("channel", "stream_id", "Mine")
			join(r, "Gus", `{"name": "Public"}`, nil)
			leave(r, "Mei", `"Nowhere", "Public"`, nil)
			leave(r, "Gus", `"general"`, nil)
			getMine(r, "Gus", nil)
			getChannels(r, "Mei", nil)
		},
	},
	{
		Area: "channels", Name: "add and remove others", Shows: "Who may put people in a channel and take them out",
		From:  []string{"test_subs.py: SubscriptionAPITest.test_can_add_subscribers_group", "test_subs.py: StreamAdminTest.test_remove_already_not_subbed", "test_subs.py: StreamAdminTest.test_can_remove_subscribers_group"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "subscribe", "unsubscribe", "get-subscribers"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", nil)
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_remove_subscribers_group": only("Noam"), "can_administer_channel_group": only("Ada")})
			for _, who := range []string{"Ines", "Mei", "Noam", "Gus"} {
				for _, channel := range []string{"Public", "Private"} {
					join(r, who, `{"name": "`+channel+`"}`, Values{"principals": "[{{Gus}}]"})
					getPeopleIn(r, "Ada", channel)
					leave(r, who, `"`+channel+`"`, Values{"principals": "[{{Mei}}]"})
					getPeopleIn(r, "Ada", channel)
				}
			}
			join(r, "Mei", `{"name": "Public"}`, Values{"principals": "[{{Mei}}]"})
			leave(r, "Mei", `"Public"`, Values{"principals": "[{{Mei}}]"})
			for _, wrong := range []string{"[{{Dora}}]", "[999999999]", `["nobody@example.com"]`, `["noam@example.com"]`, "Noam"} {
				join(r, "Mei", `{"name": "Public"}`, Values{"principals": wrong})
				leave(r, "Mei", `"Public"`, Values{"principals": wrong})
			}
			leave(r, "Mei", `"Nowhere"`, Values{"principals": "[{{Noam}}]"})
			leave(r, "Ada", `"Public"`, Values{"principals": "[{{Noam}}, {{Gus}}]"})
		},
	},
}
