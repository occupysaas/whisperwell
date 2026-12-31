// Adapted from Zulip: zerver/tests/test_invite.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const invites = "/api/v1/invites"

func invite(r *Run, who, addresses string, more Values) {
	values := Values{"invitee_emails": addresses, "stream_ids": "[]"}
	for key, value := range more {
		values[key] = value
	}
	r.Send(Request{Who: Key(who), Method: "POST", Path: invites, Values: values, Waits: "send-invites"})
}

func makeLink(r *Run, who string, values Values) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: invites + "/multiuse", Values: values, Waits: "create-invite-link"})
}

func getInvites(r *Run, who string) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: invites, Waits: "get-invites"})
}

// nameInvites calls each invitation by what comes before the @, and links by
// when they were made: Zulip lists them in no order, and nothing that makes one
// says its number.
func nameInvites(r *Run) {
	_, answer := r.ask(Request{Who: Key("Ada"), Method: "GET", Path: invites, Waits: "get-invites"})
	links := map[int64]string{}
	for i := range 100 {
		at := fmt.Sprintf("invites[%d]", i)
		value, ok := lookup(answer.body, at+".id")
		if !ok {
			// Links come after the invitations by email, and count on from them.
			for n, id := range slices.Sorted(maps.Keys(links)) {
				answer.Name("invitation", links[id], fmt.Sprint("link ", i-len(links)+n))
			}
			return
		}
		if email, ok := lookup(answer.body, at+".email"); ok {
			name, _, _ := strings.Cut(fmt.Sprint(email), "@")
			answer.Name("invitation", at+".id", name)
			continue
		}
		id, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
		if err != nil {
			r.fail("%s.id is %v, not an identifier", at, value)
		}
		links[id] = at + ".id"
	}
}

func revoke(r *Run, who, invitation string) {
	r.Send(Request{Who: Key(who), Method: "DELETE", Path: invites + "/" + invitation, Waits: "revoke-email-invite"})
}

func revokeLink(r *Run, who, link string) {
	r.Send(Request{Who: Key(who), Method: "DELETE", Path: invites + "/multiuse/" + link, Waits: "revoke-invite-link"})
}

func sendAgain(r *Run, who, invitation string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: invites + "/" + invitation + "/resend", Waits: "resend-email-invite"})
}

var invitationCases = []Case{
	{
		Area: "invitations", Name: "roles", Shows: "Each role invites people as each role",
		From: []string{"test_invite.py: InviteUserTest.test_successful_invite_user_as_owner_from_owner_account", "test_invite.py: InviteUserTest.test_invite_user_as_owner_from_admin_account",
			"test_invite.py: InviteUserTest.test_successful_invite_user_as_admin_from_admin_account", "test_invite.py: InviteUserTest.test_invite_user_as_moderator_from_moderator_account",
			"test_invite.py: InviteUserTest.test_successful_invite_user_as_guest_from_normal_account", "test_invite.py: InviteUserTest.test_guest_user_invitation"},
		Waits: []string{"update-user", "send-invites", "get-invites"},
		Run: func(r *Run) {
			changePerson(r, "Ada", "Noam", Values{"role": moderator})
			for _, who := range []string{"Ada", "Ines", "Noam", "Mei", "Gus"} {
				for _, role := range []string{owner, administrator, moderator, member, guest} {
					invite(r, who, strings.ToLower(who)+role+"@example.org", Values{"invite_as": role})
				}
			}
			nameInvites(r)
			for _, who := range []string{"Ada", "Noam", "Mei", "Gus"} {
				getInvites(r, who)
			}
		},
	},
	{
		Area: "invitations", Name: "addresses", Shows: "Several addresses, wrong ones, and those with an account",
		From: []string{"test_invite.py: InviteUserTest.test_multi_user_invite", "test_invite.py: InviteUserTest.test_missing_or_invalid_params", "test_invite.py: InviteUserTest.test_invite_existing_user",
			"test_invite.py: InviteUserTest.test_invite_some_existing_some_new", "test_invite.py: InviteUserTest.test_invite_from_now_deactivated_user", "test_invite.py: InviteUserTest.test_successful_invite_user_with_name_and_normal_one",
			"test_invite.py: InviteeEmailsParserTests"},
		Waits: []string{"send-invites", "get-invites"},
		Run: func(r *Run) {
			for _, addresses := range []string{"", "broken", "a@example.org, broken", "mei@example.com", "MEI@example.com", "dora@example.com", "mei@example.com, dora@example.com",
				"b@example.org, mei@example.com", "c@example.org\nd@example.org,  e@example.org", "Rosa Lima <rosa@example.org>, f@example.org", "g@example.org, g@example.org"} {
				invite(r, "Mei", addresses, nil)
			}
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: invites, Values: Values{"stream_ids": "[]"}, Waits: "send-invites"})
			r.Send(Request{Who: Key("Mei"), Method: "POST", Path: invites, Values: Values{"invitee_emails": "h@example.org"}, Waits: "send-invites"})
		},
	},
	{
		Area: "invitations", Name: "values", Shows: "How long an invitation works, its groups, and values that are wrong",
		From: []string{"test_invite.py: InviteUserTest.test_invite_user_as_invalid_type", "test_invite.py: InviteUserTest.test_invalid_stream", "test_invite.py: InviteUserTest.test_invalid_user_group",
			"test_invite.py: InviteUserTest.test_invite_user_with_specified_user_groups_when_cannot_add_members", "test_invite.py: InvitationsTestCase.test_get_never_expiring_invitations"},
		Waits: append([]string{"send-invites", "get-invites"}, readAndMake...),
		Run: func(r *Run) {
			nameSystemGroups(r)
			makeGroup(r, "Mei", "hers", "", nil)
			makeGroup(r, "Ada", "other", "", nil)
			for i, values := range []Values{
				{"invite_as": "150"}, {"invite_as": "member"}, {"stream_ids": "[999999999]"}, {"stream_ids": "x"}, {"group_ids": "[999999999]"}, {"group_ids": `["{role:members}"]`}, {"group_ids": `["{other}"]`},
				{"group_ids": `["{hers}"]`}, {"invite_expires_in_minutes": "null"}, {"invite_expires_in_minutes": "60"}, {"invite_expires_in_minutes": "soon"}, {"notify_referrer_on_join": "false"}, {"welcome_message_custom_text": "Hi"},
			} {
				invite(r, "Mei", fmt.Sprintf("v%d@example.org", i), values)
			}
			nameInvites(r)
			getInvites(r, "Mei")
		},
	},
	{
		Area: "invitations", Name: "manage", Shows: "Who revokes an invitation or sends it again: the inviter and administrators",
		From: []string{"test_invite.py: InvitationsTestCase.test_successful_delete_invitation", "test_invite.py: InvitationsTestCase.test_successful_member_delete_invitation", "test_invite.py: InvitationsTestCase.test_successful_resend_invitation",
			"test_invite.py: InvitationsTestCase.test_successful_member_resend_invitation", "test_invite.py: InvitationsTestCase.test_successful_get_open_invitations"},
		Waits: []string{"send-invites", "get-invites", "revoke-email-invite", "revoke-invite-link", "resend-email-invite"},
		Run: func(r *Run) {
			invite(r, "Mei", "one@example.org, two@example.org", nil)
			invite(r, "Ines", "three@example.org", Values{"invite_as": administrator})
			nameInvites(r)
			for _, who := range []string{"Ada", "Ines", "Mei", "Noam"} {
				getInvites(r, who)
			}
			for _, who := range []string{"Noam", "Gus"} {
				revoke(r, who, "{one}")
				sendAgain(r, who, "{one}")
			}
			revoke(r, "Mei", "{three}")
			revoke(r, "Mei", "{one}")
			revoke(r, "Mei", "{one}")
			sendAgain(r, "Mei", "{one}")
			revoke(r, "Ines", "{two}")
			revoke(r, "Ada", "{three}")
			revoke(r, "Ada", "999999999")
			sendAgain(r, "Ada", "999999999")
			revokeLink(r, "Ada", "999999999")
			getInvites(r, "Ada")
		},
	},
	{
		Area: "invitations", Name: "owners", Shows: "Invitations for owners, as an administrator",
		From:  []string{"test_invite.py: InvitationsTestCase.test_delete_owner_invitation", "test_invite.py: InvitationsTestCase.test_resend_owner_invitation"},
		Waits: []string{"send-invites", "get-invites", "revoke-email-invite", "resend-email-invite"},
		Run: func(r *Run) {
			invite(r, "Ada", "boss@example.org", Values{"invite_as": owner})
			nameInvites(r)
			getInvites(r, "Ada")
			revoke(r, "Ines", "{boss}")
			sendAgain(r, "Ines", "{boss}")
			getInvites(r, "Ines")
			revoke(r, "Ada", "{boss}")
		},
	},
	{
		Area: "invitations", Name: "again", Shows: "Sending an invitation again at once",
		From:  []string{"test_invite.py: InvitationsTestCase.test_resend_never_expiring_invitation"},
		Waits: []string{"send-invites", "get-invites", "resend-email-invite"},
		Run: func(r *Run) {
			invite(r, "Mei", "one@example.org", Values{"invite_expires_in_minutes": "null"})
			nameInvites(r)
			sendAgain(r, "Mei", "{one}")
			getInvites(r, "Mei")
		},
	},
	{
		Area: "invitations", Name: "links", Shows: "Links for several people: who makes, sees and revokes them",
		From: []string{"test_invite.py: MultiuseInviteTest.test_create_multiuse_link_api_call", "test_invite.py: MultiuseInviteTest.test_multiuse_link_for_inviting_as_moderator", "test_invite.py: MultiuseInviteTest.test_multiuse_link_for_inviting_as_owner",
			"test_invite.py: MultiuseInviteTest.test_create_multiuse_link_invalid_stream_api_call", "test_invite.py: MultiuseInviteTest.test_create_multiuse_link_invalid_user_group_api_call", "test_invite.py: InvitationsTestCase.test_delete_multiuse_invite"},
		Waits: []string{"update-user", "create-invite-link", "get-invites", "revoke-invite-link"},
		Run: func(r *Run) {
			changePerson(r, "Ada", "Noam", Values{"role": moderator})
			for _, who := range []string{"Noam", "Mei", "Gus"} {
				makeLink(r, who, nil)
			}
			makeLink(r, "Ines", Values{"invite_as": owner})
			makeLink(r, "Ines", Values{"stream_ids": "[999999999]"})
			makeLink(r, "Ines", Values{"group_ids": "[999999999]"})
			makeLink(r, "Ines", nil)
			makeLink(r, "Ada", Values{"invite_as": moderator, "invite_expires_in_minutes": "null"})
			nameInvites(r)
			getInvites(r, "Ada")
			getInvites(r, "Mei")
			revokeLink(r, "Mei", "{link 0}")
			revokeLink(r, "Ada", "{link 0}")
			revokeLink(r, "Ada", "{link 0}")
			getInvites(r, "Ines")
			makeLink(r, "Ada", Values{"invite_as": administrator})
		},
	},
}
