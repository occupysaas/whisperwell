// Adapted from Zulip: zerver/tests/test_events.py and
// zerver/tests/test_event_system.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

func init() {
	waits := []string{"register-queue", "get-events", "send-message", "get-user-groups"}
	// watch lets these people hear of what follows. The answer gives what came since.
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
	const older, newer = `{"notification_settings_null": true}`, `{"notification_settings_null": true, "include_deactivated_groups": true}`
	Cases = append(Cases,
		Case{
			Area: "events", Name: "people", Shows: "Other names and roles, and accounts that end and come back",
			From:  []string{"test_events.py: NormalActionsTest", "test_events.py: UserDisplayActionTest"},
			Waits: append([]string{"update-user", "deactivate-user", "reactivate-user", "create-user-group"}, waits...),
			Run: func(r *Run) {
				nameSystemGroups(r)
				makeGroup(r, "Ada", "Team", "{{Mei}}, {{Noam}}", Values{"can_mention_group": only("Noam")})
				listen := watch(r, older, []string{"Ada", "Mei", "Gus"}, "realm_user", "user_group", "realm")
				// Nobody may create accounts in the real one, so the random test has that.
				for _, values := range []Values{{"full_name": "Noam Levi"}, {"role": "300"}, {"role": "600"}, {"role": "400"}} {
					changePerson(r, "Ada", "Noam", values)
					listen()
				}
				r.Send(Request{Who: Key("Ada"), Method: "DELETE", Path: people + "/{Noam}", Waits: "deactivate-user"})
				listen()
				r.Send(Request{Who: Key("Ada"), Method: "POST", Path: people + "/{Noam}/reactivate", Waits: "reactivate-user"})
				listen()
			},
		},
		Case{
			Area: "events", Name: "groups", Shows: "Groups that begin, change and end, for programs that know groups that are turned off and for others",
			From:  []string{"test_events.py: NormalActionsTest"},
			Waits: append([]string{"create-user-group", "update-user-group", "update-user-group-members", "update-user-group-subgroups", "deactivate-user-group"}, waits...),
			Run: func(r *Run) {
				nameSystemGroups(r)
				makeGroup(r, "Ada", "Inner", "{{Gus}}", nil)
				knows, forgets := watch(r, newer, []string{"Mei"}, "user_group"), watch(r, older, []string{"Gus"}, "user_group")
				listen := func() { knows(); forgets() }
				makeGroup(r, "Ada", "Team", "{{Mei}}, {{Noam}}", nil)
				listen() // with groups inside, Zulip sends two events: docs/compat/decisions.md
				changeSubgroups(r, "Ada", "Team", Values{"add": "[{{Inner}}]"})
				listen()
				changeGroup(r, "Ada", "Team", Values{"name": "Crew", "description": "Everyone on board"})
				listen()
				changeGroup(r, "Ada", "Team", Values{"can_mention_group": `{"new": ` + only("Mei") + `}`})
				listen()
				changeMembers(r, "Ada", "Team", Values{"add": "[{{Ada}}, {{Gus}}]", "delete": "[{{Mei}}]"})
				listen()
				changeSubgroups(r, "Ada", "Team", Values{"delete": "[{{Inner}}]"})
				listen()
				changeSubgroups(r, "Ada", "Team", Values{"add": "[{{Inner}}]"})
				listen()
				endGroup(r, "Ada", "Team")
				listen()
				changeGroup(r, "Ada", "Team", Values{"name": "Old crew"})
				listen()
				changeGroup(r, "Ada", "Team", Values{"deactivated": "false"})
				listen()
			},
		},
		Case{
			Area: "events", Name: "invitations", Shows: "Who hears that there are other invitations",
			From:  []string{"test_events.py: NormalActionsTest"},
			Waits: append([]string{"send-invites", "get-invites", "revoke-email-invite", "create-invite-link"}, waits...),
			Run: func(r *Run) {
				listen := watch(r, older, []string{"Ines", "Mei", "Noam"}, "invites_changed")
				invite(r, "Mei", "h@example.org", nil)
				listen()
				nameInvites(r)
				revoke(r, "Ada", "{h}")
				listen()
				makeLink(r, "Ada", Values{"stream_ids": "[]"})
				listen()
			},
		},
		Case{
			Area: "events", Name: "state-of-the-organization", Shows: "What a program gets about people, groups, permissions and limits when it registers",
			From:  []string{"test_event_system.py: FetchInitialStateDataTest"},
			Waits: append([]string{"create-user-group", "deactivate-user-group"}, waits...),
			Run: func(r *Run) {
				nameSystemGroups(r)
				makeGroup(r, "Ada", "Team", "{{Mei}}, {{Gus}}", nil)
				makeGroup(r, "Ada", "Old", "{{Mei}}", nil)
				endGroup(r, "Ada", "Old")
				for _, who := range []string{"Ada", "Mei", "Gus"} {
					ask := func(kind, capabilities string, only ...string) {
						r.Send(Request{Who: Key(who), Method: "POST", Path: "/api/v1/register", Waits: "register-queue", Only: only,
							Values: Values{"event_types": "[]", "fetch_event_types": `["` + kind + `"]`, "client_capabilities": capabilities}})
					}
					ask("realm_user", older, "realm_users", "realm_non_active_users", "user_id", "full_name", "email", "delivery_email", "is_owner", "is_admin", "is_moderator", "is_guest",
						"can_create_public_streams", "can_create_private_streams", "can_create_streams", "can_invite_others_to_realm")
					ask("realm_user_groups", older, "realm_user_groups")
					ask("realm_user_groups", newer, "realm_user_groups")
					ask("realm", older, "realm_can_add_subscribers_group", "realm_can_create_groups", "realm_can_create_private_channel_group", "realm_can_create_public_channel_group",
						"realm_can_invite_users_group", "realm_can_manage_all_groups", "realm_can_set_delete_message_policy_group", "realm_can_set_topics_policy_group", "realm_create_multiuse_invite_group",
						"realm_direct_message_initiator_group", "realm_direct_message_permission_group", "realm_can_access_all_users_group", "realm_create_public_stream_policy", "realm_create_private_stream_policy",
						"realm_invite_required", "realm_topics_policy", "realm_mandatory_topics", "realm_empty_topic_display_name", "realm_waiting_period_threshold", "realm_message_retention_days",
						"realm_owner_full_content_access", "realm_org_type", "realm_plan_type", "realm_email_auth_enabled", "realm_password_auth_enabled",
						"max_message_length", "max_topic_length", "max_stream_name_length", "max_stream_description_length", "max_channel_folder_name_length", "max_channel_folder_description_length",
						"event_queue_longpoll_timeout_seconds")
				}
			},
		},
	)
}
