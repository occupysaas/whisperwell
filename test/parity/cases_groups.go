// Adapted from Zulip: zerver/tests/test_user_groups.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import (
	"fmt"
	"strings"
)

const groups = "/api/v1/user_groups"

// readAndMake are the operations of a case that only makes groups.
var readAndMake = []string{"get-user-groups", "create-user-group"}

func getGroups(r *Run, who string) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: groups, Values: Values{"include_deactivated_groups": "true"}, Waits: "get-user-groups"})
}

// nameSystemGroups lets a case use the names of the groups that are always there.
func nameSystemGroups(r *Run) {
	_, answer := r.ask(Request{Who: Key("Ada"), Method: "GET", Path: groups, Waits: "get-user-groups"})
	for i := range 8 {
		at := fmt.Sprintf("user_groups[%d]", i)
		name, _ := lookup(answer.body, at+".name")
		answer.Name("group", at+".id", fmt.Sprint(name))
	}
}

func tryGroup(r *Run, who string, values Values) Answer {
	return r.Send(Request{Who: Key(who), Method: "POST", Path: groups + "/create", Values: values, Waits: "create-user-group"})
}

// makeGroup makes a group with these people. More has other values.
func makeGroup(r *Run, who, name, people string, more Values) {
	values := Values{"name": name, "description": "About " + name, "members": "[" + people + "]"}
	for key, value := range more {
		values[key] = value
	}
	tryGroup(r, who, values).Name("group", "group_id", name)
}

func changeGroup(r *Run, who, group string, values Values) {
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: groups + "/{" + group + "}", Values: values, Waits: "update-user-group"})
}

func endGroup(r *Run, who, group string) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: groups + "/{" + group + "}/deactivate", Waits: "deactivate-user-group"})
}

func changeMembers(r *Run, who, group string, values Values) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: groups + "/{" + group + "}/members", Values: values, Waits: "update-user-group-members"})
}

func changeSubgroups(r *Run, who, group string, values Values) {
	r.Send(Request{Who: Key(who), Method: "POST", Path: groups + "/{" + group + "}/subgroups", Values: values, Waits: "update-user-group-subgroups"})
}

func getMembers(r *Run, who, group string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: groups + "/{" + group + "}/members", Values: values, Waits: "get-user-group-members"})
}

func getSubgroups(r *Run, who, group string, values Values) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: groups + "/{" + group + "}/subgroups", Values: values, Waits: "get-user-group-subgroups"})
}

var groupCases = []Case{
	{
		Area: "groups", Name: "system groups", Shows: "The groups that follow from the roles, and who is in them",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_user_group_get", "test_user_groups.py: UserGroupAPITestCase.test_editing_system_user_groups", "test_user_groups.py: UserGroupAPITestCase.test_get_user_group_members"},
		Waits: []string{"get-user-groups", "get-user-group-members", "get-user-group-subgroups", "update-user-group", "deactivate-user-group", "update-user-group-members"},
		Run: func(r *Run) {
			nameSystemGroups(r)
			for _, who := range []string{"Ada", "Mei", "Gus"} {
				getGroups(r, who)
			}
			for _, name := range []string{"nobody", "owners", "administrators", "moderators", "fullmembers", "members", "everyone", "internet"} {
				getMembers(r, "Mei", "role:"+name, nil)
				getMembers(r, "Mei", "role:"+name, Values{"direct_member_only": "true"})
				getSubgroups(r, "Mei", "role:"+name, nil)
			}
			getSubgroups(r, "Mei", "role:members", Values{"direct_subgroup_only": "true"})
			changeGroup(r, "Ada", "role:members", Values{"name": "Us"})
			changeMembers(r, "Ada", "role:members", Values{"add": "[{{Gus}}]"})
			endGroup(r, "Ada", "role:members")
		},
	},
	{
		Area: "groups", Name: "create", Shows: "Who may make a group, and what its name, people and settings can be",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_user_group_create", "test_user_groups.py: UserGroupAPITestCase.test_creating_groups_with_subgroups", "test_user_groups.py: UserGroupAPITestCase.test_set_group_settings_during_user_group_creation"},
		Waits: readAndMake,
		Run: func(r *Run) {
			nameSystemGroups(r)
			tryGroup(r, "Gus", Values{"name": "Guests", "description": "", "members": "[]"})
			makeGroup(r, "Mei", "Crew", "{{Mei}}, {{Noam}}", nil)
			makeGroup(r, "Noam", "crew", "", Values{"subgroups": "[{{Crew}}]"})
			tryGroup(r, "Mei", Values{"name": "Crew", "description": "", "members": "[]"})
			for _, name := range []string{"", " ", "@Crew", "role:crew", "user:1", "stream:1", "channel:1", strings.Repeat("a", 101)} {
				tryGroup(r, "Mei", Values{"name": name, "description": "", "members": "[]"})
			}
			tryGroup(r, "Mei", Values{"name": "Nobody", "description": "", "members": "[999999999]"})
			tryGroup(r, "Mei", Values{"name": "Dora", "description": "", "members": "[{{Dora}}]"})
			tryGroup(r, "Mei", Values{"name": "None", "description": "", "members": "[]", "subgroups": "[999999999]"})
			makeGroup(r, "Mei", "Settings", "", Values{
				"can_manage_group": "{{role:moderators}}", "can_join_group": `{"direct_members": [{{Noam}}, {{Gus}}], "direct_subgroups": [{{Crew}}]}`,
				"can_leave_group": `{"direct_members": [], "direct_subgroups": [{{role:members}}]}`, "can_mention_group": `{"direct_members": [], "direct_subgroups": []}`,
				"can_remove_members_group": "{{role:nobody}}",
			})
			for _, setting := range []string{"can_add_members_group", "can_join_group", "can_leave_group", "can_manage_group", "can_mention_group", "can_remove_members_group"} {
				for i, value := range []string{"{{role:internet}}", "{{role:everyone}}", "999999999", `{"direct_members": [{{Dora}}], "direct_subgroups": []}`, `{"direct_members": [{{Mei}}], "direct_subgroups": [999999999]}`} {
					name := fmt.Sprint(setting, i)
					if i == 1 && (setting == "can_leave_group" || setting == "can_mention_group") {
						makeGroup(r, "Mei", name, "", Values{setting: value}) // only these can be for guests
						continue
					}
					tryGroup(r, "Mei", Values{"name": name, "description": "", "members": "[]", setting: value})
				}
			}
			getGroups(r, "Mei")
		},
	},
	{
		Area: "groups", Name: "change", Shows: "Name, description and settings, by someone who manages the group and others",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_user_group_update", "test_user_groups.py: UserGroupAPITestCase.test_update_user_group_permission_settings", "test_user_groups.py: UserGroupAPITestCase.test_update_can_mention_group_setting_with_previous_value_passed", "test_user_groups.py: UserGroupAPITestCase.test_user_group_update_to_already_existing_name"},
		Waits: []string{"get-user-groups", "create-user-group", "update-user-group"},
		Run: func(r *Run) {
			nameSystemGroups(r)
			makeGroup(r, "Mei", "Crew", "{{Mei}}", nil)
			makeGroup(r, "Noam", "Pilots", "{{Noam}}", nil)
			changeGroup(r, "Mei", "Crew", nil)
			for _, who := range []string{"Noam", "Ines", "Gus", "Ada", "Mei"} {
				changeGroup(r, who, "Crew", Values{"name": "Crew of " + who, "description": "By " + who})
			}
			for _, name := range []string{"Pilots", "", "role:x", "Crew of Mei"} {
				changeGroup(r, "Mei", "Crew", Values{"name": name})
			}
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {{role:members}}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {{Pilots}}, "old": {{role:nobody}}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {{Pilots}}, "old": {{role:members}}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {"direct_members": [{{Noam}}], "direct_subgroups": [{{Pilots}}]}, "old": {"direct_members": [], "direct_subgroups": [{{Pilots}}]}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {"direct_members": [{{Mei}}, {{Gus}}], "direct_subgroups": []}, "old": {"direct_members": [{{Noam}}], "direct_subgroups": [{{Pilots}}]}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {{role:internet}}}`})
			changeGroup(r, "Mei", "Crew", Values{"can_leave_group": `{"new": {{role:everyone}}}`})
			changeGroup(r, "Mei", "Crew", Values{"description": "Not kept", "can_add_members_group": `{"new": 999999999}`})
			getGroups(r, "Mei")
			// Whoever gives it away can't take it back.
			changeGroup(r, "Mei", "Crew", Values{"can_manage_group": `{"new": {{Pilots}}}`})
			changeGroup(r, "Mei", "Crew", Values{"description": "Mine"})
			changeGroup(r, "Noam", "Crew", Values{"description": "Now mine"})
			r.Send(Request{Who: Key("Ada"), Method: "PATCH", Path: groups + "/999999999", Values: Values{"name": "x"}, Waits: "update-user-group"})
			getGroups(r, "Mei")
		},
	},
	{
		Area: "groups", Name: "members", Shows: "Adding, removing, joining and leaving, by each setting",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_update_members_of_user_group", "test_user_groups.py: UserGroupAPITestCase.test_adding_yourself_to_group", "test_user_groups.py: UserGroupAPITestCase.test_leaving_a_group"},
		Waits: []string{"get-user-groups", "create-user-group", "update-user-group", "update-user-group-members", "get-user-group-members"},
		Run: func(r *Run) {
			nameSystemGroups(r)
			makeGroup(r, "Mei", "Crew", "{{Mei}}", nil)
			changeMembers(r, "Mei", "Crew", nil)
			changeMembers(r, "Mei", "Crew", Values{"add": "[]"})
			for _, who := range []string{"Noam", "Ines", "Gus"} {
				changeMembers(r, who, "Crew", Values{"add": "[{{" + who + "}}]"})
				changeMembers(r, who, "Crew", Values{"delete": "[{{Mei}}]"})
			}
			changeMembers(r, "Mei", "Crew", Values{"add": "[{{Noam}}, {{Gus}}]"})
			changeMembers(r, "Mei", "Crew", Values{"add": "[{{Ada}}, {{Noam}}]"})
			changeMembers(r, "Mei", "Crew", Values{"add": "[{{Dora}}]"})
			changeMembers(r, "Mei", "Crew", Values{"add": "[999999999]"})
			changeMembers(r, "Mei", "Crew", Values{"delete": "[{{Ada}}]"})
			changeMembers(r, "Mei", "Crew", Values{"delete": "[999999999]"})
			changeMembers(r, "Mei", "Crew", Values{"add": "[{{Ada}}]", "delete": "[{{Ines}}]"}) // nothing of it
			getMembers(r, "Mei", "Crew", nil)
			changeMembers(r, "Gus", "Crew", Values{"delete": "[{{Gus}}]"}) // everyone may leave, but not guests may change groups
			changeMembers(r, "Noam", "Crew", Values{"delete": "[{{Noam}}]"})
			changeMembers(r, "Noam", "Crew", Values{"add": "[{{Noam}}]"})
			changeGroup(r, "Mei", "Crew", Values{"can_join_group": `{"new": {{role:members}}}`, "can_leave_group": `{"new": {{role:nobody}}}`})
			changeMembers(r, "Noam", "Crew", Values{"add": "[{{Noam}}, {{Ada}}]"})
			changeMembers(r, "Noam", "Crew", Values{"add": "[{{Noam}}]"})
			changeMembers(r, "Noam", "Crew", Values{"delete": "[{{Noam}}]"})
			changeGroup(r, "Mei", "Crew", Values{"can_remove_members_group": `{"new": {"direct_members": [{{Noam}}], "direct_subgroups": []}}`})
			changeMembers(r, "Noam", "Crew", Values{"delete": "[{{Gus}}, {{Noam}}]"})
			changeMembers(r, "Ada", "Crew", Values{"add": "[{{Ada}}, {{Gus}}]"})
			getMembers(r, "Mei", "Crew", nil)
		},
	},
	{
		Area: "groups", Name: "groups inside groups", Shows: "Putting groups inside others, never in a circle, and who is then in which",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_updating_subgroups_of_user_group", "test_user_groups.py: UserGroupAPITestCase.test_get_is_user_group_member_status", "test_user_groups.py: UserGroupAPITestCase.test_get_subgroups_of_user_group", "test_user_groups.py: UserGroupAPITestCase.test_guest_users_cannot_access_user_group_endpoints"},
		Waits: []string{"get-user-groups", "create-user-group", "update-user-group-subgroups", "update-user-group-members", "get-user-group-members", "get-user-group-subgroups", "get-is-user-group-member"},
		Run: func(r *Run) {
			nameSystemGroups(r)
			makeGroup(r, "Mei", "Outer", "{{Mei}}", nil)
			makeGroup(r, "Mei", "Middle", "{{Noam}}", nil)
			makeGroup(r, "Noam", "Inner", "{{Gus}}", nil)
			changeSubgroups(r, "Mei", "Outer", nil)
			changeSubgroups(r, "Mei", "Outer", Values{"add": "[{{Middle}}]"})
			changeSubgroups(r, "Mei", "Outer", Values{"add": "[{{Middle}}]"})
			changeSubgroups(r, "Mei", "Middle", Values{"add": "[{{Inner}}]"})
			changeSubgroups(r, "Noam", "Inner", Values{"add": "[{{Outer}}]"})
			changeSubgroups(r, "Noam", "Inner", Values{"add": "[{{Inner}}]"})
			changeSubgroups(r, "Noam", "Outer", Values{"add": "[{{Inner}}]"})
			changeSubgroups(r, "Ines", "Outer", Values{"delete": "[{{Middle}}]"})
			changeSubgroups(r, "Mei", "Outer", Values{"add": "[999999999]"})
			changeSubgroups(r, "Mei", "Outer", Values{"delete": "[{{Inner}}]"})
			for _, only := range []string{"false", "true"} {
				getMembers(r, "Mei", "Outer", Values{"direct_member_only": only})
				getSubgroups(r, "Mei", "Outer", Values{"direct_subgroup_only": only})
				for _, whom := range []string{"Mei", "Noam", "Gus", "Ada", "Dora"} {
					r.Send(Request{Who: Key("Mei"), Method: "GET", Path: groups + "/{Outer}/members/{" + whom + "}", Values: Values{"direct_member_only": only}, Waits: "get-is-user-group-member"})
				}
			}
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: groups + "/{Outer}/members/999999999", Waits: "get-is-user-group-member"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: groups + "/999999999/members/{Mei}", Waits: "get-is-user-group-member"})
			r.Send(Request{Who: Key("Gus"), Method: "GET", Path: groups + "/{Outer}/members/{Gus}", Waits: "get-is-user-group-member"})
			getMembers(r, "Gus", "Outer", nil)
			getSubgroups(r, "Gus", "Outer", nil)
			changeMembers(r, "Mei", "Outer", Values{"add_subgroups": "[{{role:owners}}]", "delete_subgroups": "[{{Middle}}]", "delete": "[{{Mei}}]"})
			getMembers(r, "Mei", "Outer", nil)
		},
	},
	{
		Area: "groups", Name: "deactivate", Shows: "A group that something uses stays. Others can be deactivated and come back",
		From:  []string{"test_user_groups.py: UserGroupAPITestCase.test_user_group_deactivation", "test_user_groups.py: UserGroupAPITestCase.test_user_group_deactivation_with_group_used_for_settings", "test_user_groups.py: UserGroupAPITestCase.test_user_group_reactivation"},
		Waits: []string{"get-user-groups", "create-user-group", "update-user-group-subgroups", "update-user-group", "deactivate-user-group", "get-user-group-members", "update-user-group-members"},
		Run: func(r *Run) {
			nameSystemGroups(r)
			makeGroup(r, "Mei", "Crew", "{{Mei}}, {{Noam}}", nil)
			makeGroup(r, "Mei", "Outer", "", Values{"subgroups": "[{{Crew}}]"})
			makeGroup(r, "Mei", "Uses", "", Values{"can_join_group": "{{Crew}}", "can_leave_group": `{"direct_members": [{{Mei}}], "direct_subgroups": [{{Crew}}]}`})
			for _, who := range []string{"Noam", "Ines", "Gus", "Mei"} {
				endGroup(r, who, "Crew")
			}
			changeSubgroups(r, "Mei", "Outer", Values{"delete": "[{{Crew}}]"})
			endGroup(r, "Mei", "Crew")
			endGroup(r, "Mei", "Uses")
			endGroup(r, "Mei", "Crew")
			endGroup(r, "Mei", "Crew")
			getMembers(r, "Mei", "Crew", nil)
			changeSubgroups(r, "Mei", "Outer", Values{"add": "[{{Crew}}]"})
			changeGroup(r, "Mei", "Outer", Values{"can_join_group": `{"new": {{Crew}}}`})
			changeGroup(r, "Mei", "Outer", Values{"can_join_group": `{"new": {"direct_members": [{{Mei}}], "direct_subgroups": [{{Crew}}]}}`})
			changeMembers(r, "Mei", "Crew", Values{"add": "[{{Ada}}]"})
			tryGroup(r, "Mei", Values{"name": "Crew", "description": "", "members": "[]"})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: groups, Waits: "get-user-groups"})
			changeGroup(r, "Mei", "Crew", Values{"description": "Still here"})
			changeGroup(r, "Mei", "Crew", Values{"deactivated": "true"})
			changeGroup(r, "Noam", "Crew", Values{"deactivated": "false"})
			changeGroup(r, "Mei", "Crew", Values{"deactivated": "false"})
			changeGroup(r, "Mei", "Crew", Values{"deactivated": "true"})
			getGroups(r, "Mei")
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: groups + "/999999999/deactivate", Waits: "deactivate-user-group"})
		},
	},
}
