// Adapted from Zulip: zerver/tests/test_users.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

import "fmt"

const people = "/api/v1/users"

// readPerson asks for someone, so that a change can be seen.
func readPerson(r *Run, who, whom string) {
	r.Send(Request{Who: Key(who), Method: "GET", Path: people + "/{" + whom + "}", Waits: "get-user"})
}

func changePerson(r *Run, who, whom string, values Values) {
	r.Send(Request{Who: Key(who), Method: "PATCH", Path: people + "/{" + whom + "}", Values: values, Waits: "update-user"})
}

// The numbers of the roles.
const (
	owner         = "100"
	administrator = "200"
	moderator     = "300"
	member        = "400"
	guest         = "600"
)

var peopleCases = []Case{
	{
		Area: "people", Name: "list", Shows: "Everyone, as an owner, a member and a guest, and only some people",
		From: []string{"test_users.py: GetProfileTest", "test_users.py: BulkUsersTest"}, Waits: []string{"get-users"},
		Run: func(r *Run) {
			ask := func(who Who, values Values) {
				r.Send(Request{Who: who, Method: "GET", Path: people, Values: values, Waits: "get-users"})
			}
			for _, name := range []string{"Ada", "Mei", "Gus"} {
				ask(Key(name), nil)
			}
			ask(Key("Mei"), Values{"client_gravatar": "false", "include_custom_profile_fields": "true"})
			ask(Key("Mei"), Values{"user_ids": "[{{Noam}}, {{Dora}}]"})
			ask(Key("Mei"), Values{"user_ids": "[{{Noam}}, 999999999]"})
			ask(Key("Mei"), Values{"user_ids": "[]"})
			ask(Key("Mei"), Values{"user_ids": "Noam"})
			ask(Key("Mei"), Values{"user_ids": `["Noam"]`})
			ask(Key("Mei"), Values{"client_gravatar": "perhaps"})
		},
	},
	{
		Area: "people", Name: "one person", Shows: "Someone by their number and their address, someone deactivated and nobody",
		From: []string{"test_users.py: GetProfileTest", "test_users.py: PermissionTest.test_access_user_by_id"}, Waits: []string{"get-user", "get-user-by-email"},
		Run: func(r *Run) {
			for _, who := range []string{"Ada", "Mei", "Gus"} {
				readPerson(r, who, "Noam")
				readPerson(r, who, "Dora")
			}
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/{Noam}", Waits: "get-user",
				Values: Values{"client_gravatar": "false", "include_custom_profile_fields": "true"}})
			r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/999999999", Waits: "get-user"})
			for _, email := range []string{"noam@example.com", "NOAM@example.com", "dora@example.com", "nobody@example.com", "nobody"} {
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/" + email, Waits: "get-user-by-email"})
			}
		},
	},
	{
		Area: "people", Name: "me", Shows: "What someone sees about themselves",
		From: []string{"test_users.py: GetProfileTest.test_get_user_profile"}, Waits: []string{"get-own-user"},
		Run: func(r *Run) {
			for _, who := range []string{"Ada", "Ines", "Mei", "Gus"} {
				r.Send(Request{Who: Key(who), Method: "GET", Path: people + "/me", Waits: "get-own-user"})
			}
		},
	},
	{
		Area: "people", Name: "roles as an owner", Shows: "An owner gives and takes every role, but someone has to stay an owner",
		From: []string{"test_users.py: PermissionTest.test_owner_api", "test_users.py: PermissionTest.check_user_role_change"}, Waits: []string{"update-user", "get-user"},
		Run: func(r *Run) {
			for _, role := range []string{guest, moderator, administrator, member} {
				changePerson(r, "Ada", "Noam", Values{"role": role})
				readPerson(r, "Ada", "Noam")
			}
			changePerson(r, "Ada", "Ada", Values{"role": administrator})
			changePerson(r, "Ada", "Noam", Values{"role": owner})
			readPerson(r, "Ada", "Noam")
			changePerson(r, "Ada", "Noam", Values{"role": member})
			changePerson(r, "Ada", "Dora", Values{"role": guest})
			readPerson(r, "Ada", "Dora")
			for _, role := range []string{"150", "0", "member", `"400"`, "400.5", "null"} {
				changePerson(r, "Ada", "Noam", Values{"role": role})
			}
		},
	},
	{
		Area: "people", Name: "roles as others", Shows: "Administrators change every role but the owner's, and others none",
		From: []string{"test_users.py: PermissionTest.test_admin_api", "test_users.py: PermissionTest.test_user_cannot_promote_to_admin"}, Waits: []string{"update-user", "get-user"},
		Run: func(r *Run) {
			changePerson(r, "Ines", "Noam", Values{"role": owner})
			changePerson(r, "Ines", "Ines", Values{"role": owner})
			changePerson(r, "Ines", "Ada", Values{"role": member})
			changePerson(r, "Ines", "Ada", Values{"role": owner}) // the one that Ada has
			changePerson(r, "Ines", "Noam", Values{"role": moderator})
			readPerson(r, "Ines", "Noam")
			for _, who := range []string{"Noam", "Mei", "Gus"} { // Noam is a moderator now
				changePerson(r, who, "Dora", Values{"role": guest})
				changePerson(r, who, who, Values{"role": administrator})
			}
			changePerson(r, "Ines", "Ines", Values{"role": member})
			changePerson(r, "Ines", "Noam", Values{"role": member})
		},
	},
	{
		Area: "people", Name: "names", Shows: "Names that are allowed and not, and who may change them",
		From: []string{"test_users.py: PermissionTest.test_admin_user_can_change_full_name", "test_users.py: PermissionTest.test_admin_cannot_set_full_name_with_invalid_characters",
			"test_users.py: PermissionTest.test_not_allowed_format"}, Waits: []string{"update-user", "get-user"},
		Run: func(r *Run) {
			for _, name := range []string{"Noam Levi", "  Noam  L. ", "Noam|15", "Noam|15a", "", "  ", "Noam*", "@Noam", "No\nam", "Mei Tanaka", "陽 נעם", fmt.Sprintf("%0100d", 0), fmt.Sprintf("%0101d", 0)} {
				changePerson(r, "Ines", "Noam", Values{"full_name": name})
				readPerson(r, "Ines", "Noam")
			}
			changePerson(r, "Ines", "Ada", Values{"full_name": "Ada B."})
			changePerson(r, "Mei", "Noam", Values{"full_name": "Someone"})
			changePerson(r, "Mei", "Mei", Values{"full_name": "Someone"})
			changePerson(r, "Ines", "Noam", nil)
			changePerson(r, "Ines", "Noam", Values{"profile_data": "[]"})
			changePerson(r, "Ines", "Noam", Values{"profile_data": `[{"id": 999999999, "value": "x"}]`})
			changePerson(r, "Ines", "Noam", Values{"full_name": "Not kept", "profile_data": `[{"id": 999999999, "value": ""}]`})
			readPerson(r, "Ines", "Noam")
			r.Send(Request{Who: Key("Ines"), Method: "PATCH", Path: people + "/999999999", Values: Values{"full_name": "Nobody"}, Waits: "update-user"})
		},
	},
	{
		Area: "people", Name: "change by address", Shows: "Changing someone who is named by their address",
		From: []string{"test_users.py: UpdateUserByEmailEndpointTest"}, Waits: []string{"update-user-by-email", "get-user"},
		Run: func(r *Run) {
			for _, q := range []struct{ who, email string }{{"Ines", "noam@example.com"}, {"Ines", "NOAM@example.com"}, {"Ines", "nobody@example.com"}, {"Mei", "noam@example.com"}, {"Ines", "dora@example.com"}} {
				r.Send(Request{Who: Key(q.who), Method: "PATCH", Path: people + "/" + q.email, Values: Values{"full_name": q.who + " chose this", "role": moderator}, Waits: "update-user-by-email"})
			}
			readPerson(r, "Ines", "Noam")
			readPerson(r, "Ines", "Dora")
		},
	},
	{
		Area: "people", Name: "new address", Shows: "Changing an email address needs a permission that only the server gives. Ines has it",
		From: []string{"test_users.py: AdminChangeUserEmailTest"}, Waits: []string{"update-user", "get-user"},
		Run: func(r *Run) {
			for _, who := range []string{"Ada", "Mei"} {
				changePerson(r, who, "Noam", Values{"new_email": "new@example.com"})
			}
			for _, email := range []string{"new", "", "mei@example.com", "MEI@example.com", "dora@example.com", "new@example.com", "new@example.com"} {
				changePerson(r, "Ines", "Noam", Values{"new_email": email})
			}
			readPerson(r, "Ines", "Noam")
			changePerson(r, "Ines", "Ada", Values{"new_email": "other@example.com"})
		},
	},
	{
		Area: "people", Name: "create", Shows: "Creating an account needs a permission that only the server gives. Ines has it",
		From: []string{"test_users.py: AdminCreateUserTest"}, Waits: []string{"create-user", "get-user"},
		Run: func(r *Run) {
			create := func(who string, values Values) Answer {
				return r.Send(Request{Who: Key(who), Method: "POST", Path: people, Values: values, Waits: "create-user"})
			}
			romeo := Values{"email": "Romeo@example.com", "password": Password, "full_name": " Romeo Montague "}
			for _, who := range []string{"Ada", "Mei", "Gus"} {
				create(who, romeo)
			}
			create("Ines", nil)
			create("Ines", Values{"email": "romeo@example.com"})
			create("Ines", Values{"email": "romeo@example.com", "password": Password})
			create("Ines", Values{"email": "broken", "password": Password, "full_name": "Romeo"})
			create("Ines", Values{"email": "romeo@example.com", "password": Password, "full_name": "@Romeo"})
			create("Ines", Values{"email": "romeo@example.com", "password": Password, "full_name": " "})
			create("Ines", Values{"email": "MEI@example.com", "password": Password, "full_name": "Romeo"})
			create("Ines", Values{"email": "dora@example.com", "password": Password, "full_name": "Romeo"})
			create("Ines", romeo).Name("person", "user_id", "Romeo")
			readPerson(r, "Mei", "Romeo")
			create("Ines", romeo)
		},
	},
	{
		Area: "people", Name: "deactivate", Shows: "Who may deactivate whom, and what is left of them",
		From: []string{"test_users.py: ActivateTest"}, Waits: []string{"deactivate-user", "get-user", "reactivate-user"},
		Run: func(r *Run) {
			end := func(who, whom string, values Values) {
				r.Send(Request{Who: Key(who), Method: "DELETE", Path: people + "/{" + whom + "}", Values: values, Waits: "deactivate-user"})
			}
			back := func(who, whom string) {
				r.Send(Request{Who: Key(who), Method: "POST", Path: people + "/{" + whom + "}/reactivate", Waits: "reactivate-user"})
			}
			end("Mei", "Noam", nil)
			end("Mei", "Mei", nil)
			end("Gus", "Noam", nil)
			end("Ines", "Ada", nil)
			end("Ada", "Ada", nil)
			end("Ada", "Dora", nil)
			r.Send(Request{Who: Key("Ada"), Method: "DELETE", Path: people + "/999999999", Waits: "deactivate-user"})
			end("Ines", "Noam", nil)
			readPerson(r, "Ines", "Noam")
			end("Ines", "Noam", nil)
			back("Mei", "Noam")
			back("Ines", "Noam")
			readPerson(r, "Ines", "Noam")
			back("Ines", "Noam")
			back("Ines", "Dora")
			r.Send(Request{Who: Key("Ada"), Method: "POST", Path: people + "/999999999/reactivate", Waits: "reactivate-user"})
			end("Ines", "Ines", nil)
		},
	},
	{
		Area: "people", Name: "deactivate oneself", Shows: "Anyone can end their own account, except the last owner",
		From: []string{"test_users.py: ActivateTest", "test_users.py: DeactivateActionsTest"}, Waits: []string{"deactivate-own-user", "get-user"},
		Run: func(r *Run) {
			for _, who := range []string{"Ada", "Mei", "Gus", "Ines"} {
				r.Send(Request{Who: Key(who), Method: "DELETE", Path: people + "/me", Waits: "deactivate-own-user"})
			}
			for _, whom := range []string{"Mei", "Gus", "Ines"} {
				readPerson(r, "Ada", whom)
			}
		},
	},
}
