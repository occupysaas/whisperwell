// Adapted from Zulip: zerver/tests/test_custom_profile_data.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked over HTTP.

package parity

import "strings"

func init() {
	waits := []string{"get-custom-profile-fields", "create-custom-profile-field", "update-custom-profile-field", "delete-custom-profile-field", "reorder-custom-profile-fields",
		"update-profile-data", "remove-profile-data", "update-user", "get-user", "get-own-user", "register-queue", "get-events", "send-message"}
	type calls struct {
		field func(who, method, id string, v Values) Answer
		own   func(who, method, data string)
	}
	with := func(r *Run) calls {
		return calls{func(who, method, id string, v Values) Answer {
			waits := map[string]string{"POST": "create-custom-profile-field", "PATCH": "update-custom-profile-field", "DELETE": "delete-custom-profile-field"}[method]
			path := "/api/v1/realm/profile_fields"
			if id != "" {
				path += "/" + place(id)
			} else if method == "PATCH" {
				waits = "reorder-custom-profile-fields"
			}
			return r.Send(Request{Who: Key(who), Method: method, Path: path, Values: v, Waits: waits})
		}, func(who, method, data string) {
			waits := map[string]string{"PATCH": "update-profile-data", "DELETE": "remove-profile-data"}[method]
			r.Send(Request{Who: Key(who), Method: method, Path: people + "/me/profile_data", Values: Values{"data": data}, Waits: waits})
		}}
	}
	list := func(r *Run, who string) {
		r.Send(Request{Who: Key(who), Method: "GET", Path: "/api/v1/realm/profile_fields", Waits: "get-custom-profile-fields"})
	}
	choices := `{"b": {"text": "Blue & <green>", "order": "1"}, "a": {"text": "Ambér", "order": "2"}}`
	long := func(n int) string { return strings.Repeat("é", n) }
	Cases = append(Cases,
		Case{Area: "people", Name: "fields", Shows: "Setting up profile fields: every kind, what is refused, their order, and who hears it",
			From:  []string{"test_custom_profile_data.py: CreateCustomProfileFieldTest", "test_custom_profile_data.py: UpdateCustomProfileFieldTest", "test_custom_profile_data.py: ReorderCustomProfileFieldTest"},
			Waits: waits,
			Run: func(r *Run) {
				do := with(r)
				// A new organization has some fields.
				do.field("Mei", "POST", "", Values{"name": "Phone", "field_type": "1"})
				q := r.Queue("Mei", "custom_profile_fields")
				do.field("Ada", "POST", "", Values{"name": " Phone ", "field_type": "1", "hint": "With the country", "display_in_profile_summary": "true", "use_for_user_matching": "true"}).Name("field", "id", "phone")
				do.field("Ada", "POST", "", Values{"name": "Team", "field_type": "3", "field_data": choices, "required": "true", "editable_by_user": "false"}).Name("field", "id", "team")
				do.field("Ada", "POST", "", Values{"field_type": "7", "field_data": `{"subtype": "github"}`}).Name("field", "id", "github")
				do.field("Ada", "POST", "", Values{"name": "Wiki", "field_type": "7", "field_data": `{"subtype": "custom", "url_pattern": "https://wiki.example.com/%(username)s"}`}).Name("field", "id", "wiki")
				do.field("Ada", "POST", "", Values{"name": "Who", "field_type": "6"}).Name("field", "id", "who")
				list(r, "Mei")
				r.Settle()
				q.Read()
				for _, v := range []Values{
					{"name": " ", "field_type": "1"}, {"field_type": "1"}, {"name": long(41), "field_type": "1"}, {"name": "x", "hint": long(81), "field_type": "1"},
					{"name": "x", "field_type": "9"}, {"name": "x"}, {"name": "Phone", "field_type": "1"}, {"name": "x", "field_type": "2", "use_for_user_matching": "true"},
					{"name": "x", "field_type": "6", "display_in_profile_summary": "true"},
					{"name": "x", "field_type": "3"}, {"name": "x", "field_type": "3", "field_data": "{}"},
					{"name": "x", "field_type": "3", "field_data": `{"a": {"text": "A", "order": "1"}, "b": {"text": "A", "order": "2"}}`},
					{"name": "x", "field_type": "3", "field_data": `{"a": {"text": " ", "order": "1"}}`}, {"name": "x", "field_type": "3", "field_data": `{" ": {"text": "A", "order": "1"}}`},
					{"name": "x", "field_type": "3", "field_data": `{"a": {"text": "A"}}`}, {"name": "x", "field_type": "3", "field_data": `{"a": {"text": "A", "order": "1", "more": "1"}}`},
					{"name": "x", "field_type": "3", "field_data": `{"a": "A"}`},
					{"name": "x", "field_type": "7"}, {"name": "x", "field_type": "7", "field_data": `{"subtype": ""}`}, {"name": "x", "field_type": "7", "field_data": `{"subtype": "nowhere"}`},
					{"name": "x", "field_type": "7", "field_data": `{"subtype": "custom", "url_pattern": "https://example.com"}`},
					{"name": "x", "field_type": "7", "field_data": `{"subtype": "custom", "url_pattern": "%(username)s"}`},
					{"name": "x", "field_type": "7", "field_data": `{"subtype": "custom", "more": "1"}`},
				} {
					do.field("Ada", "POST", "", v)
				}
				do.field("Ada", "PATCH", "phone", Values{"name": "Mobile", "hint": "", "required": "true"})
				do.field("Ada", "PATCH", "phone", Values{"name": "Team"})
				do.field("Ada", "PATCH", "phone", Values{"name": ""})
				do.field("Ada", "PATCH", "phone", nil)
				do.field("Ada", "PATCH", "github", Values{"name": "Code"})
				do.field("Ada", "PATCH", "github", Values{"name": "GitHub username", "required": "true"})
				do.field("Ada", "PATCH", "team", Values{"field_data": "{}"})
				do.field("Ada", "PATCH", "999999999", Values{"name": "x"})
				do.field("Mei", "PATCH", "phone", Values{"name": "x"})
				do.field("Ada", "PATCH", "", Values{"order": "[{{phone}}]"})
				do.field("Ada", "PATCH", "", Values{"order": "[{{who}},{{wiki}},{{github}},{{team}},{{phone}}]"})
				list(r, "Ada")
				do.field("Ada", "DELETE", "who", nil)
				do.field("Ada", "DELETE", "999999999", nil)
				do.field("Mei", "DELETE", "wiki", nil)
				getState(r, "Mei", "custom_profile_fields", "custom_profile_fields", nil)
				getState(r, "Mei", "custom_profile_fields", "custom_profile_field_types", nil)
				getState(r, "Mei", "realm", "realm_default_external_accounts", nil)
				r.Settle()
				q.Read()
			}},
		Case{Area: "people", Name: "profile", Shows: "What people say in the fields of their profile, by themselves and through an administrator, and who hears it",
			From:  []string{"test_custom_profile_data.py: UpdateCustomProfileFieldTest", "test_custom_profile_data.py: DeleteCustomProfileFieldTest", "test_custom_profile_data.py: ListCustomProfileFieldTest"},
			Waits: waits,
			Run: func(r *Run) {
				do := with(r)
				for _, f := range []struct{ name, kind, more string }{{"phone", "1", ""}, {"about", "2", ""}, {"team", "3", choices}, {"born", "4", ""}, {"site", "5", ""}, {"who", "6", ""}, {"wiki", "7", `{"subtype": "custom", "url_pattern": "https://wiki.example.com/%(username)s"}`}, {"says", "8", ""}} {
					v := Values{"name": f.name, "field_type": f.kind}
					if f.more != "" {
						v["field_data"] = f.more
					}
					if f.name == "team" {
						v["editable_by_user"] = "false"
					}
					do.field("Ada", "POST", "", v).Name("field", "id", f.name)
				}
				q := r.Queue("Ada", "realm_user", "custom_profile_fields")
				say := func(field, value string) { do.own("Mei", "PATCH", `[{"id": {{`+field+`}}, "value": `+value+`}]`) }
				look := func() {
					r.Send(Request{Who: Key("Ada"), Method: "GET", Path: people + "/{Mei}", Values: Values{"include_custom_profile_fields": "true", "client_gravatar": "false"}, Waits: "get-user"})
				}
				do.own("Mei", "PATCH", `[{"id": {{phone}}, "value": "**12**"}, {"id": {{about}}, "value": "Tea\n\n* <b>"}, {"id": {{born}}, "value": "1990-02-28"}, {"id": {{site}}, "value": "https://example.com/me"}, {"id": {{who}}, "value": [{{Ada}},{{Noam}}]}, {"id": {{wiki}}, "value": "m/ei"}, {"id": {{says}}, "value": "they/them"}]`)
				say("phone", `"**12**"`)
				look()
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: people + "/me", Only: []string{"profile_data"}, Waits: "get-own-user"})
				for _, v := range [][2]string{{"phone", `"` + long(51) + `"`}, {"phone", `""`}, {"about", `"` + long(501) + `"`}, {"team", `"a"`}, {"born", `"2020-2-3"`}, {"born", `"2021-02-29"`}, {"born", `""`},
					{"site", `"example"`}, {"site", `"javascript:alert(1)"`}, {"who", `[999999999]`}, {"who", `[]`}, {"wiki", `"` + long(51) + `"`}, {"says", `"` + long(51) + `"`}} {
					say(v[0], v[1])
				}
				do.own("Mei", "PATCH", `[{"id": 999999999, "value": "x"}]`)
				do.own("Mei", "PATCH", `[]`)
				changePerson(r, "Ada", "Mei", Values{"profile_data": `[{"id": {{team}}, "value": "b"}, {"id": {{phone}}, "value": "13"}, {"id": {{site}}, "value": ""}]`})
				changePerson(r, "Ada", "Mei", Values{"profile_data": `[{"id": {{team}}, "value": "c"}]`})
				changePerson(r, "Noam", "Mei", Values{"profile_data": `[{"id": {{phone}}, "value": "c"}]`})
				look()
				do.field("Ada", "PATCH", "team", Values{"field_data": `{"a": {"text": "Amber", "order": "1"}}`})
				do.own("Mei", "DELETE", `[{{born}}, {{site}}]`)
				do.own("Mei", "DELETE", `[{{team}}]`)
				do.own("Mei", "DELETE", `[999999999]`)
				do.field("Ada", "DELETE", "about", nil)
				look()
				r.Settle()
				q.Read()
			}},
	)
}
