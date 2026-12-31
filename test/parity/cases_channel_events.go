// Adapted from Zulip: zerver/tests/test_events.py, zerver/tests/test_event_system.py
// and zerver/tests/test_channel_fetch.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

func init() {
	about := []string{"stream", "subscription", "channel_folder", "default_streams"}
	waits := []string{"register-queue", "get-events", "send-message", "get-user-groups", "get-streams", "create-channel", "subscribe", "unsubscribe", "update-stream"}
	archives := `{"notification_settings_null": false, "archived_channels": true}`
	// watch lets these people hear of what follows. listen gives what came since.
	watch := func(r *Run, capabilities string, names []string, about ...string) (listen func()) {
		queues := []*Queue{}
		for _, name := range names {
			queues = append(queues, r.QueueWith(name, Values{"client_capabilities": capabilities}, about...))
		}
		return func() {
			r.Settle()
			for _, q := range queues {
				q.Read()
			}
		}
	}
	role := func(r *Run, who, value string) {
		r.Send(Request{Who: Key("Ada"), Method: "PATCH", Path: people + "/{" + who + "}", Values: Values{"role": value}, Waits: "update-user"})
	}
	Cases = append(Cases,
		Case{
			Area: "events", Name: "joining", Shows: "Who hears of a new channel, and of people who come and go",
			From: []string{"test_events.py: SubscribeActionTest"}, Waits: waits,
			Run: func(r *Run) {
				nameGeneral(r)
				listen := watch(r, archives, []string{"Ada", "Mei", "Gus"}, about...)
				makeChannel(r, "Ada", "Open", Values{"subscribers": "[{{Ada}}]"})
				listen()
				makeChannel(r, "Ada", "Closed", Values{"subscribers": "[{{Ada}}, {{Noam}}]", "invite_only": "true"})
				listen()
				join(r, "Ada", `{"name": "Open"}`, Values{"principals": "[{{Gus}}]"})
				listen()
				join(r, "Ada", `{"name": "Closed"}`, Values{"principals": "[{{Mei}}]"})
				listen()
				leave(r, "Ada", `"Closed"`, Values{"principals": "[{{Noam}}]"})
				listen()
				leave(r, "Ada", `"Closed"`, Values{"principals": "[{{Mei}}]"})
				listen()
				leave(r, "Ada", `"Open"`, Values{"principals": "[{{Gus}}]"})
				listen()
			},
		},
		Case{
			Area: "events", Name: "keeping-messages", Shows: "For how many days messages are kept: who changes it, and what programs hear",
			From: []string{"test_retention.py", "test_subs.py: StreamAdminTest", "test_realm.py: RealmTest"}, Waits: append([]string{"update-realm", "get-stream-by-id", "update-user"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Gus}}]", "message_retention_days": "90"})
				getChannel(r, "Mei", "Tea")
				role(r, "Mei", "200")
				listen := watch(r, archives, []string{"Noam", "Gus"}, "stream", "realm")
				for _, days := range []string{"30", `"unlimited"`, `"realm_default"`, "0", "-1", `"soon"`} {
					for _, who := range []string{"Ada", "Mei"} {
						changeChannel(r, who, "Tea", Values{"message_retention_days": days})
						if days != `"realm_default"` {
							r.Send(Request{Who: Key(who), Method: "PATCH", Path: "/api/v1/realm", Values: Values{"message_retention_days": days}, Waits: "update-realm"})
						}
					}
					listen()
					getChannel(r, "Noam", "Tea")
				}
			},
		},
		Case{
			Area: "events", Name: "channel-settings", Shows: "What programs hear when a channel changes",
			From: []string{"test_events.py: SubscribeActionTest", "test_events.py: NormalActionsTest"}, Waits: append([]string{"add-default-stream", "remove-default-stream", "update-subscription-settings"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Gus}}]"})
				listen := watch(r, archives, []string{"Mei", "Gus"}, about...)
				for _, values := range []Values{
					{"new_name": "Coffee"},
					{"description": "Black & strong"},
					{"topics_policy": `"disable_empty_topic"`},
					{"can_send_message_group": `{"new": {{role:administrators}}}`},
					{"can_administer_channel_group": `{"new": ` + only("Mei") + `}`},
					{"can_administer_channel_group": `{"new": {{role:nobody}}}`},
					{"is_private": "true"},
					{"can_subscribe_group": `{"new": ` + only("Mei") + `}`},
					{"can_subscribe_group": `{"new": {{role:nobody}}}`},
					{"is_private": "false"},
				} {
					changeChannel(r, "Ada", "Tea", values)
					listen()
				}
				setDefault(r, "Ada", "POST", "{{Tea}}")
				listen()
				setDefault(r, "Ada", "DELETE", "{{Tea}}")
				listen()
				setOwn(r, "Gus", "Tea", "is_muted", "true")
				setOwn(r, "Gus", "Tea", "pin_to_top", "true")
				setOwn(r, "Gus", "Tea", "push_notifications", "true")
				listen()
			},
		},
		Case{
			Area: "events", Name: "archiving", Shows: "Archived channels, for programs that know them and for older ones",
			From: []string{"test_events.py: SubscribeActionTest"}, Waits: append([]string{"archive-stream"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Gus}}]"})
				// Ours also say who is in it to older programs. Zulip forgets that.
				newer, older := watch(r, archives, []string{"Mei", "Gus"}, about...), watch(r, `{"notification_settings_null": false}`, []string{"Mei", "Gus"}, "stream")
				archiveChannel(r, "Ada", "Tea")
				newer()
				older()
				changeChannel(r, "Ada", "Tea", Values{"is_archived": "false"})
				newer()
				older()
			},
		},
		Case{
			Area: "events", Name: "guests", Shows: "Becoming a guest, and a member again",
			From: []string{"test_events.py: NormalActionsTest"}, Waits: append([]string{"update-user"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeChannel(r, "Ada", "Tea", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				makeChannel(r, "Ada", "Plan", Values{"subscribers": "[{{Ada}}]"})
				// Ours also send the default channels, which guests don't see. Zulip doesn't.
				listen := watch(r, archives, []string{"Mei"}, "stream", "subscription")
				role(r, "Mei", "600")
				listen()
				role(r, "Mei", "400")
				listen()
				role(r, "Mei", "200")
				listen()
			},
		},
		Case{
			Area: "events", Name: "folders", Shows: "What everyone hears about folders",
			From: []string{"test_events.py: ChannelFolderActionTest"}, Waits: append([]string{"create-channel-folder", "update-channel-folder", "patch-channel-folders"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeChannel(r, "Ada", "Tea", nil)
				listen := watch(r, archives, []string{"Gus"}, about...)
				makeFolder(r, "Ada", "One", "The first")
				makeFolder(r, "Ada", "Two", "")
				listen()
				sortFolders(r, "Ada", "[{{Two}}, {{One}}]")
				listen()
				changeFolder(r, "Ada", "One", Values{"name": "First", "description": "New"})
				changeFolder(r, "Ada", "Two", Values{"is_archived": "true"})
				listen()
			},
		},
		Case{
			Area: "events", Name: "state", Shows: "What a program gets about channels when it registers",
			From: []string{"test_event_system.py: FetchInitialStateDataTest", "test_channel_fetch.py: GetSubscribersTest"}, Waits: append([]string{"archive-stream", "create-channel-folder"}, waits...),
			Run: func(r *Run) {
				nameGeneral(r)
				makeFolder(r, "Ada", "One", "")
				makeChannel(r, "Ada", "Closed", Values{"subscribers": "[{{Ada}}, {{Mei}}]", "invite_only": "true"})
				makeChannel(r, "Ada", "Hidden", Values{"subscribers": "[{{Ada}}]", "invite_only": "true"})
				makeChannel(r, "Ada", "Left", Values{"subscribers": "[{{Ada}}, {{Mei}}, {{Gus}}]"})
				makeChannel(r, "Ada", "Never", Values{"subscribers": "[{{Ada}}]"})
				makeChannel(r, "Ada", "Old", Values{"subscribers": "[{{Ada}}, {{Mei}}]"})
				leave(r, "Ada", `"Left"`, Values{"principals": "[{{Mei}}, {{Gus}}]"})
				archiveChannel(r, "Ada", "Old")
				for _, who := range []string{"Ada", "Mei", "Gus"} {
					for _, more := range []Values{{}, {"include_subscribers": "true", "client_capabilities": archives}} {
						values := Values{"event_types": "[]", "fetch_event_types": `["subscription", "stream", "channel_folders", "default_streams"]`}
						for name, value := range more {
							values[name] = value
						}
						r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/register", Values: values, Waits: "register-queue"})
					}
				}
			},
		},
	)
}
