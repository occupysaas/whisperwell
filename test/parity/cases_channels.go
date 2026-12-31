// Adapted from Zulip: zerver/tests/test_subs.py,
// zerver/tests/test_subscription_settings.py and zerver/tests/test_channel_*.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import (
	"fmt"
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

func changeChannel(r *Run, who, channel string, values Values) {
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: streams + "/" + place(channel), Values: values, Waits: "update-stream"})
}

func archiveChannel(r *Run, who, channel string) {
	r.Send(Request{Who: Key(who), Method: "DELETE", Path: streams + "/" + place(channel), Waits: "archive-stream"})
}

// place is a name in a path, or a number that belongs to nothing.
func place(name string) string {
	if name == "999999999" {
		return name
	}
	return "{" + name + "}"
}

func setDefault(r *Run, who, method, channel string) {
	id := map[string]string{"POST": "add-default-stream", "DELETE": "remove-default-stream"}[method]
	r.Send(Request{Who: Key(who), Method: method, Path: "/api/v1/default_streams", Values: Values{"stream_id": channel}, Waits: id})
}

func setOwn(r *Run, who, channel, property, value string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: subscriptions + "/properties", Waits: "update-subscription-settings",
		Values: Values{"subscription_data": `[{"stream_id": {{` + channel + `}}, "property": "` + property + `", "value": ` + value + `}]`}})
}

const folders = "/api/v1/channel_folders"

func tryFolder(r *Run, who, name, description string) Answer {
	return r.Send(Request{Who: Key(who), Method: "POST", Path: folders + "/create", Values: Values{"name": name, "description": description}, Waits: "create-channel-folder"})
}

func makeFolder(r *Run, who, name, description string) {
	tryFolder(r, who, name, description).Name("folder", "channel_folder_id", name)
}

func getFolders(r *Run, who string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: folders, Values: values, Waits: "get-channel-folders"})
}

func sortFolders(r *Run, who, order string) {
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: folders, Values: Values{"order": order}, Waits: "patch-channel-folders"})
}

func changeFolder(r *Run, who, folder string, values Values) {
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: folders + "/" + place(folder), Values: values, Waits: "update-channel-folder"})
}

var channelCases = []Case{
	{
		Area: "channels", Name: "directory membership", Shows: "Leaving, rejoining and adding a person who is already in the channel",
		From:  []string{"test_subs.py: SubscriptionAPITest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "unsubscribe", "subscribe", "get-subscribers"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Maps", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
			leave(r, "Ada", `"Maps"`, nil)
			getChannels(r, "Ada", Values{"include_all": "true", "include_default": "true"})
			join(r, "Ada", `{"name":"Maps"}`, nil)
			join(r, "Ada", `{"name":"Maps"}`, Values{"principals": "[{{Mei}}, {{Noam}}]"})
			getPeopleIn(r, "Ada", "Maps")
		},
	},
	{
		Area: "channels", Name: "directory access", Shows: "What a member sees when a channel becomes private and they are removed",
		From:  []string{"test_subs.py: SubscriptionAPITest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "update-stream", "unsubscribe", "get-subscribers", "get-stream-by-id"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Plans", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
			changeChannel(r, "Ada", "Plans", Values{"is_private": "true", "history_public_to_subscribers": "false"})
			getChannel(r, "Mei", "Plans")
			leave(r, "Ada", `"Plans"`, Values{"principals": "[{{Mei}}]"})
			getPeopleIn(r, "Mei", "Plans")
			getChannel(r, "Mei", "Plans")
		},
	},
	{
		Area: "channels", Name: "create", Shows: "New channels with every kind of value, and what they look like",
		From:  []string{"test_channel_creation.py: TestCreateStreams.test_create_stream_using_add_channel", "test_subs.py: SubscriptionAPITest"},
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
		From:  []string{"test_channel_creation.py: TestCreateStreams", "test_subs.py: SubscriptionAPITest.test_user_settings_for_creating_public_streams"},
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
		From:  []string{"test_channel_access.py: AccessStreamTest", "test_channel_fetch.py: GetStreamsTest", "test_channel_fetch.py: GetSubscribersTest"},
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
		From:  []string{"test_subs.py: SubscriptionAPITest", "test_subscription_settings.py: SubscriptionPropertiesTest"},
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
		From:  []string{"test_channel_permissions.py: ChannelSubscriptionPermissionTest", "test_subs.py: StreamAdminTest.test_remove_already_not_subbed", "test_channel_permissions.py: ChannelSubscriptionPermissionTest.test_can_remove_subscribers_group"},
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
	{
		Area: "channels", Name: "change", Shows: "Changing each part of a channel, and values that are wrong",
		From:  []string{"test_subs.py: StreamAdminTest", "test_channel_permissions.py: ChannelSubscriptionPermissionTest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "update-stream", "get-stream-by-id", "create-channel-folder"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Other", nil)
			makeChannel(r, "Mei", "Lunch", Values{"subscribers": "[{{Mei}}]"})
			makeFolder(r, "Ada", "Food", "")
			for _, values := range []Values{
				{"new_name": " LUNCH "}, {"description": "Where\nto eat"}, {"topics_policy": "disable_empty_topic"}, {"folder_id": "{{Food}}"},
				{"can_send_message_group": `{"new": {{role:administrators}}}`}, {"can_send_message_group": `{"new": ` + only("Mei") + `, "old": {{role:administrators}}}`},
				{"can_subscribe_group": `{"new": ` + only("Noam") + `}`}, {"is_private": "true"},
			} {
				changeChannel(r, "Mei", "Lunch", values)
				getChannel(r, "Mei", "Lunch")
			}
			changeChannel(r, "Mei", "Lunch", Values{"history_public_to_subscribers": "true", "can_create_topic_group": `{"new": {{role:members}}}`})
			getChannel(r, "Mei", "Lunch")
			changeChannel(r, "Mei", "Lunch", Values{"is_private": "false", "folder_id": "null", "can_send_message_group": `{"new": {"direct_members": [], "direct_subgroups": []}}`})
			getChannel(r, "Noam", "Lunch")
			for _, values := range []Values{
				nil, {"new_name": "LUNCH"}, {"new_name": "other"}, {"new_name": ""}, {"new_name": strings.Repeat("n", 61)}, {"description": strings.Repeat("d", 1025)}, {"history_public_to_subscribers": "false"},
				{"is_web_public": "true"}, {"is_web_public": "true", "is_private": "true"}, {"is_default_stream": "true"}, {"default_push_notifications": "true"},
				{"message_retention_days": "30"}, {"can_delete_any_message_group": `{"new": {{role:nobody}}}`}, {"folder_id": "999999999"}, {"is_archived": "false"}, {"is_archived": "true"},
				{"can_send_message_group": `{"new": {{role:members}}, "old": {{role:members}}}`}, {"can_send_message_group": `{"new": {{role:internet}}}`}, {"can_subscribe_group": `{"new": {{role:everyone}}}`},
				{"is_private": "true"}, {"topics_policy": "never"},
			} {
				changeChannel(r, "Mei", "Lunch", values)
			}
			changeChannel(r, "Ada", "Lunch", Values{"is_default_stream": "true", "default_push_notifications": "true"})
			changeChannel(r, "Ada", "Lunch", Values{"is_private": "true"})
			changeChannel(r, "Ada", "999999999", Values{"description": "x"})
			getChannels(r, "Ada", Values{"include_default": "true"})
		},
	},
	{
		Area: "channels", Name: "who changes a channel", Shows: "Who may change and archive public and private channels",
		From:  []string{"test_subs.py: StreamAdminTest", "test_channel_access.py: AccessStreamTest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "update-stream", "archive-stream", "get-stream-by-id", "get-subscriptions", "unsubscribe"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", Values{"subscribers": "[{{Mei}}]", "can_administer_channel_group": only("Noam")})
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true", "subscribers": "[{{Mei}}]", "can_administer_channel_group": only("Noam")})
			for _, who := range []string{"Ines", "Mei", "Noam", "Gus"} {
				for _, channel := range []string{"Public", "Private"} {
					changeChannel(r, who, channel, Values{"description": "by " + who})
					if who != "Ines" && who != "Noam" {
						archiveChannel(r, who, channel)
					}
				}
			}
			for _, who := range []string{"Ines", "Noam"} {
				changeChannel(r, who, "Private", Values{"is_private": "false"})
				changeChannel(r, who, "Private", Values{"can_add_subscribers_group": `{"new": {{role:members}}}`})
				changeChannel(r, who, "Private", Values{"can_subscribe_group": `{"new": {{role:members}}}`})
				changeChannel(r, who, "Private", Values{"can_subscribe_group": `{"new": {{role:nobody}}}`})
				changeChannel(r, who, "Private", Values{"can_remove_subscribers_group": `{"new": {{role:members}}}`})
			}
			archiveChannel(r, "Noam", "Private")
			archiveChannel(r, "Noam", "Private")
			getChannel(r, "Mei", "Private")
			getChannels(r, "Mei", nil)
			getChannels(r, "Mei", Values{"exclude_archived": "false"})
			getMine(r, "Mei", nil)
			tryChannel(r, "Mei", "private", nil)
			changeChannel(r, "Noam", "Private", Values{"description": "archived"})
			changeChannel(r, "Noam", "Private", Values{"is_archived": "false"})
			changeChannel(r, "Mei", "Private", Values{"description": "not mine"})
			leave(r, "Mei", `"Private"`, nil)
			archiveChannel(r, "Ines", "Private")
			changeChannel(r, "Ines", "Private", Values{"is_archived": "false"})
			archiveChannel(r, "Ines", "999999999")
		},
	},
	{
		Area: "channels", Name: "default channels", Shows: "Choosing the channels that new accounts start in",
		From:  []string{"test_default_channels.py: DefaultStreamTest", "test_subs.py: StreamAdminTest.test_deactivate_stream_removes_default_stream"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "add-default-stream", "remove-default-stream", "archive-stream"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Mei", "Public", nil)
			makeChannel(r, "Mei", "Private", Values{"invite_only": "true"})
			makeChannel(r, "Ada", "Inside", Values{"invite_only": "true", "subscribers": "[{{Ada}}]"})
			for _, method := range []string{"POST", "DELETE"} {
				for _, channel := range []string{"{{Public}}", "{{Private}}", "{{Inside}}", "999999999", "x"} {
					setDefault(r, "Ada", method, channel)
				}
				setDefault(r, "Mei", method, "{{Public}}")
				setDefault(r, "Ada", "POST", "{{Public}}")
			}
			getChannels(r, "Ada", Values{"include_default": "true"})
			archiveChannel(r, "Mei", "Public")
			setDefault(r, "Ada", "POST", "{{Public}}")
			getChannels(r, "Ada", Values{"include_default": "true", "exclude_archived": "false"})
		},
	},
	{
		Area: "channels", Name: "own settings", Shows: "Someone's own color, muting and notifications of a channel",
		From:  []string{"test_subscription_settings.py: SubscriptionPropertiesTest", "test_subs.py: SubscriptionRestApiTest.test_api_invalid_property"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "update-subscription-settings", "update-subscription-property", "get-subscriptions"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", nil)
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true"})
			setOwn(r, "Mei", "general", "color", `"#123abc"`)
			for _, property := range []string{"is_muted", "pin_to_top", "desktop_notifications", "audible_notifications", "push_notifications", "email_notifications", "wildcard_mentions_notify"} {
				setOwn(r, "Mei", "general", property, "true")
			}
			getMine(r, "Mei", nil)
			setOwn(r, "Mei", "general", "in_home_view", "true")
			setOwn(r, "Mei", "general", "is_muted", `"yes"`)
			setOwn(r, "Mei", "general", "color", `"red"`)
			setOwn(r, "Mei", "general", "color", "true")
			setOwn(r, "Mei", "general", "active", "true")
			setOwn(r, "Mei", "Public", "is_muted", "true")
			setOwn(r, "Mei", "Private", "is_muted", "true")
			for _, values := range []Values{{"property": "pin_to_top", "value": "false"}, {"property": "color", "value": "#ffffff"}, {"property": "color", "value": "white"}, {"property": "is_muted", "value": "maybe"}, {"property": "is_muted"}} {
				r.Send(Request{Who: Key("Mei"), Method: "PATCH", Path: subscriptions + "/{general}", Values: values, Waits: "update-subscription-property"})
			}
			getMine(r, "Mei", nil)
		},
	},
	{
		Area: "channels", Name: "folders", Shows: "Making, changing, sorting and archiving folders",
		From:  []string{"test_channel_folders.py: ChannelFolderCreationTest", "test_channel_folders.py: GetChannelFoldersTest", "test_channel_folders.py: UpdateChannelFoldersTest", "test_channel_folders.py: ReorderChannelFolderTest"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "update-stream", "create-channel-folder", "update-channel-folder", "patch-channel-folders", "get-channel-folders"},
		Run: func(r *Run) {
			nameGeneral(r)
			tryFolder(r, "Mei", "Hers", "")
			makeFolder(r, "Ada", "One", "The first")
			makeFolder(r, "Ines", "Two", "")
			for _, name := range []string{"one", "", " ", strings.Repeat("n", 61), "a\nb"} {
				tryFolder(r, "Ada", name, "")
			}
			tryFolder(r, "Ada", "Long", strings.Repeat("d", 1025))
			getFolders(r, "Gus", nil)
			sortFolders(r, "Ada", "[{{Two}}, {{One}}]")
			sortFolders(r, "Ada", "[{{Two}}]")
			sortFolders(r, "Ada", "[{{Two}}, {{Two}}, {{One}}]")
			sortFolders(r, "Mei", "[{{One}}, {{Two}}]")
			getFolders(r, "Mei", nil)
			changeFolder(r, "Mei", "One", Values{"name": "Hers"})
			changeFolder(r, "Ada", "One", Values{"name": "two"})
			changeFolder(r, "Ada", "One", Values{"name": "First", "description": "New"})
			changeFolder(r, "Ada", "999999999", Values{"name": "x"})
			makeChannel(r, "Ada", "Lunch", Values{"folder_id": "{{One}}"})
			changeFolder(r, "Ada", "One", Values{"is_archived": "true"})
			changeChannel(r, "Ada", "Lunch", Values{"folder_id": "null"})
			changeFolder(r, "Ada", "One", Values{"is_archived": "true"})
			getFolders(r, "Mei", nil)
			getFolders(r, "Mei", Values{"include_archived": "true"})
			changeFolder(r, "Ada", "One", Values{"is_archived": "false"})
			getFolders(r, "Mei", nil)
		},
	},
	{
		Area: "channels", Name: "invitations", Shows: "Inviting people to channels",
		From:  []string{"test_invite.py: InviteUserTest.test_invalid_stream", "test_invite.py: InviteUserTest.test_invite_without_permission_to_subscribe_others"},
		Waits: []string{"get-user-groups", "get-streams", "create-channel", "archive-stream", "send-invites", "create-invite-link"},
		Run: func(r *Run) {
			nameGeneral(r)
			makeChannel(r, "Ada", "Public", nil)
			makeChannel(r, "Ada", "Private", Values{"invite_only": "true"})
			makeChannel(r, "Ada", "Hers", Values{"invite_only": "true", "subscribers": "[{{Mei}}]"})
			makeChannel(r, "Ada", "Archived", nil)
			archiveChannel(r, "Ada", "Archived")
			for i, channels := range []string{"[{{Public}}, {{general}}]", "[{{Private}}]", "[{{Hers}}]", "[{{Archived}}]", "[{{Public}}, {{Private}}]"} {
				for _, who := range []string{"Ines", "Mei"} {
					invite(r, who, fmt.Sprintf("%s%d@example.org", strings.ToLower(who), i), Values{"stream_ids": channels, "include_realm_default_subscriptions": "true"})
				}
				makeLink(r, "Ines", Values{"stream_ids": channels})
			}
		},
	},
}
