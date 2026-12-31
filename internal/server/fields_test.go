package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestProfileFields(t *testing.T) {
	t.Parallel()
	s, ada, mei, guest, id := newPeopleSite(t)
	const all, mine = "/realm/profile_fields", "/users/me/profile_data"
	add := func(name, kind string, more ...string) string {
		return fmt.Sprint(ada.zulip(200, "POST", all, form(append([]string{"name", name, "field_type", kind}, more...)...)).at("id"))
	}
	queue := fmt.Sprint(mei.zulip(200, "POST", "/register", form("event_types", `["custom_profile_fields","realm_user"]`)).at("queue_id"))

	mei.refused("Must be an organization administrator", "POST", all, form("name", "Phone", "field_type", "1"))
	phone := add(" Phone ", "1", "hint", "With the country", "display_in_profile_summary", "true", "use_for_user_matching", "true")
	about := add("About", "2")
	team := add("Team", "3", "field_data", `{"b":{"text":"<Blue>","order":"1"},"a":{"text":"Amber","order":"2"}}`, "editable_by_user", "false")
	born := add("Birthday", "4", "display_in_profile_summary", "true")
	site := add("Site", "5")
	mentor := add("Mentor", "6")
	github := add("", "7", "field_data", `{"subtype":"github"}`)
	wiki := add("Wiki", "7", "field_data", `{"subtype":"custom","url_pattern":"https://wiki.example.com/%(username)s"}`)
	says := add("Pronouns", "8")
	list := ada.zulip(200, "GET", all, "").at("custom_fields").([]any)
	equal(t, "the first", fmt.Sprint(list[0]), "map[display_in_profile_summary:true editable_by_user:true field_data: hint:With the country id:"+phone+" name:Phone order:"+phone+" required:false type:1 use_for_user_matching:true]")
	equal(t, "choices in their order", list[2].(object)["field_data"], `{"b":{"text":"<Blue>","order":"1"},"a":{"text":"Amber","order":"2"}}`)
	equal(t, "a known site", list[6].(object)["name"], "GitHub username")
	equal(t, "state", fmt.Sprint(mei.zulip(200, "POST", "/register", "").at("custom_profile_fields")), fmt.Sprint(list))

	for _, wrong := range []struct{ says, body string }{
		{"Label cannot be blank.", form("name", " ", "field_type", "1")},
		{"name is too long (limit: 40 characters)", form("name", strings.Repeat("é", 41), "field_type", "1")},
		{"hint is too long (limit: 80 characters)", form("name", "x", "hint", strings.Repeat("é", 81), "field_type", "1")},
		{"Invalid field type.", form("name", "x", "field_type", "9")},
		{"A field with that label already exists.", form("name", "Phone", "field_type", "1")},
		{"Only 2 custom profile fields can be displayed in the profile summary.", form("name", "x", "field_type", "1", "display_in_profile_summary", "true")},
		{"Field type not supported for use for user matching.", form("name", "x", "field_type", "2", "use_for_user_matching", "true")},
		{"Field must have at least one choice.", form("name", "x", "field_type", "3")},
		{"Field must not have duplicate choices.", form("name", "x", "field_type", "3", "field_data", `{"a":{"text":"A","order":"1"},"b":{"text":"A","order":"2"}}`)},
		{`field_data["text"] cannot be blank.`, form("name", "x", "field_type", "3", "field_data", `{"a":{"text":" ","order":"1"}}`)},
		{"subtype key is missing from field_data", form("name", "x", "field_type", "7")},
		{"Invalid external account type", form("name", "x", "field_type", "7", "field_data", `{"subtype":"nowhere"}`)},
		{"URL pattern must contain '%(username)s'.", form("name", "x", "field_type", "7", "field_data", `{"subtype":"custom","url_pattern":"https://example.com"}`)},
		{`field_data["url_pattern"] is not a URL`, form("name", "x", "field_type", "7", "field_data", `{"subtype":"custom","url_pattern":"javascript:%(username)s"}`)},
		{"field_data is too long (limit: 20000 bytes)", form("name", "x", "field_type", "3", "field_data", `{"a":{"text":"`+strings.Repeat("a", 20_000)+`","order":"1"}}`)},
		{"value is too long (limit: 50 characters)", form("name", "x", "field_type", "3", "field_data", `{"`+strings.Repeat("a", 51)+`":{"text":"A","order":"1"}}`)},
		{"Invalid field_data", form("name", "x", "field_type", "3", "field_data", `{"a":1}`)},
	} {
		ada.refused(wrong.says, "POST", all, wrong.body)
	}

	// What people say about themselves.
	say := func(field, value string) string { return form("data", `[{"id":`+field+`,"value":`+value+`}]`) }
	for _, wrong := range []struct{ says, field, value string }{
		{"Field id 999 not found.", "999", `"x"`},
		{"Phone is too long (limit: 50 characters)", phone, `"` + strings.Repeat("é", 51) + `"`},
		{"Phone is not a string", phone, `[1]`},
		{"About is too long (limit: 500 characters)", about, `"` + strings.Repeat("é", 501) + `"`},
		{"You are not allowed to change this field. Contact an administrator to update it.", team, `"a"`},
		{"Birthday is not a date", born, `"2020-2-30"`},
		{"Site is not a URL", site, `"javascript:alert(1)"`},
		{"Site is not a URL", site, `"https://"`},
		{"User IDs is not a list", mentor, `"x"`},
		{"User IDs[0] is not an integer", mentor, `["x"]`},
		{"Invalid user IDs: 999", mentor, `[999,` + s.ada + `]`},
	} {
		mei.refused(wrong.says, "PATCH", mine, say(wrong.field, wrong.value))
	}
	mei.refused("value field is missing: Field required", "PATCH", mine, form("data", `[{"id":`+phone+`}]`))
	mei.refused("Too many profile fields (limit: 100)", "PATCH", mine, form("data", "["+strings.Repeat(`{"id":1,"value":"a"},`, 100)+`{"id":1,"value":"a"}]`))
	// One wrong answer keeps the others from being saved.
	mei.refused("Site is not a URL", "PATCH", mine, form("data", `[{"id":`+phone+`,"value":"1"},{"id":`+site+`,"value":"x"}]`))
	equal(t, "nothing yet", s.count("SELECT count(*) FROM profile_values"), 0)
	mei.zulip(200, "PATCH", mine, form("data", `[{"id":`+phone+`,"value":"**12**"},{"id":`+site+`,"value":"https://example.com/me"},{"id":`+mentor+`,"value":[`+s.ada+`]},{"id":`+born+`,"value":"1990-02-28"},{"id":`+github+`,"value":"mei"},{"id":`+wiki+`,"value":"m/ei"},{"id":`+says+`,"value":"they/them"}]`))
	mei.zulip(200, "PATCH", mine, say(phone, `"**12**"`)) // the same again tells nobody
	path := "/users/" + s.mei + "?include_custom_profile_fields=true"
	said := func(c *client, field string) string {
		return fmt.Sprint(c.zulip(200, "GET", path, "").at("user", "profile_data", field))
	}
	equal(t, "formatted", said(ada, phone), "map[rendered_value:<p><strong>12</strong></p> value:**12**]")
	equal(t, "people", said(ada, mentor), "map[value:["+s.ada+"]]")

	// It's the same for all readers, so it has no link to what only some can see.
	secret := s.newChannel(mei, "Secret")
	mei.zulip(200, "PATCH", mine, say(about, `"#**Secret** <b>"`))
	equal(t, "no link", said(ada, about), "map[rendered_value:<p>#<strong>Secret</strong> &lt;b&gt;</p> value:#**Secret** <b>]")

	// A guest sees it of the people that they share something with.
	s.exec("UPDATE users SET role=600 WHERE user_id=$1", id)
	s.exec("UPDATE subscriptions SET active=false WHERE user_id=$1", id)
	hidden := fmt.Sprint(guest.zulip(200, "POST", "/register", form("event_types", `["realm_user","realm"]`)).at("queue_id"))
	mei.zulip(200, "PATCH", mine, say(says, `"she/her"`))
	s.exec("SELECT tell_everyone('realm','update',NULL,'presence_disabled')") // it marks the end
	some, _ := guest.nextEvents(hidden, "-1")
	equal(t, "a guest hears", fmt.Sprint(len(some), " ", some[0].(object)["type"]), "1 realm")
	equal(t, "a guest sees", fmt.Sprint(guest.zulip(200, "GET", path, "").at("user", "profile_data")), "map[]")
	s.putIn(secret, s.mei, id)
	equal(t, "shared", said(guest, says), "map[value:she/her]")

	// Administrators answer for others, who get one message about it.
	ada.zulip(200, "PATCH", "/users/"+s.mei, form("profile_data", `[{"id":`+team+`,"value":"b"},{"id":`+phone+`,"value":""},{"id":`+site+`,"value":"https://example.com/me"}]`))
	equal(t, "for others", said(mei, team), "map[value:b]")
	equal(t, "message", s.one("SELECT content FROM messages ORDER BY message_id DESC LIMIT 1"), "@_**Ada Bello|"+s.ada+"** changed these parts of your profile:\n\n* Phone\n* Team")
	ada.refused("'c' is not a valid choice for 'Team'.", "PATCH", "/users/"+s.mei, form("profile_data", `[{"id":`+team+`,"value":"c"}]`))

	// Fields change, move and go.
	one := func(field string) string { return all + "/" + field }
	ada.refused("Default custom field cannot be updated.", "PATCH", one(github), form("name", "Code"))
	ada.zulip(200, "PATCH", one(github), form("name", "GitHub username", "required", "true"))
	ada.refused("Field id 999 not found.", "PATCH", one("999"), form("name", "x"))
	ada.refused("A field with that label already exists.", "PATCH", one(phone), form("name", "About"))
	ada.zulip(200, "PATCH", one(team), form("field_data", `{"a":{"text":"Amber","order":"1"}}`))
	equal(t, "a choice that is gone", said(ada, team), "<nil>")
	ada.refused("Invalid order mapping.", "PATCH", all, form("order", "["+phone+"]"))
	order := strings.Join([]string{says, wiki, github, mentor, site, born, team, about, phone}, ",")
	ada.zulip(200, "PATCH", all, form("order", "["+order+"]"))
	mei.zulip(200, "DELETE", mine, form("data", "["+mentor+","+phone+"]"))
	equal(t, "removed", said(ada, mentor), "<nil>")
	ada.zulip(200, "DELETE", one(says), "")
	equal(t, "its answers go too", said(ada, says), "<nil>")

	var told []string
	for last := "-1"; len(told) == 0 || !strings.HasPrefix(told[len(told)-1], "8 fields"); {
		var some []any
		some, last = mei.nextEvents(queue, last)
		for _, e := range some {
			e := e.(object)
			if fields, ok := e["fields"].([]any); ok {
				told = append(told, fmt.Sprint(len(fields), " fields, first ", fields[0].(object)["name"]))
			} else if e["person"].(object)["custom_profile_field"] != nil {
				told = append(told, strings.TrimPrefix(fmt.Sprint(e["person"].(object)["custom_profile_field"]), "map"))
			}
		}
	}
	names := strings.NewReplacer(":"+phone+" ", ":phone ", ":"+about+" ", ":about ", ":"+team+" ", ":team ", ":"+born+" ", ":born ", ":"+site+" ", ":site ", ":"+mentor+" ", ":mentor ", ":"+github+" ", ":github ", ":"+wiki+" ", ":wiki ", ":"+says+" ", ":says ", "["+s.ada+"]", "[Ada]")
	equal(t, "events", names.Replace(strings.Join(told[9:], "\n")), `[id:phone rendered_value:<p><strong>12</strong></p> value:**12**]
[id:site value:https://example.com/me]
[id:mentor value:[Ada]]
[id:born value:1990-02-28]
[id:github value:mei]
[id:wiki value:m/ei]
[id:says value:they/them]
[id:about rendered_value:<p>#<strong>Secret</strong> &lt;b&gt;</p> value:#**Secret** <b>]
[id:says value:she/her]
[id:phone value:<nil>]
[id:team value:b]
9 fields, first Phone
[id:team value:<nil>]
9 fields, first Phone
9 fields, first Pronouns
[id:mentor value:<nil>]
8 fields, first Wiki`)

	s.exec("UPDATE users SET bot_type=1 WHERE user_id=$1", s.mei)
	mei.refused("This endpoint does not accept bot requests.", "PATCH", mine, say(about, `"x"`))
}

func TestLinks(t *testing.T) {
	t.Parallel()
	_, ada, _, _, _ := newPeopleSite(t)
	field := fmt.Sprint(ada.zulip(200, "POST", "/realm/profile_fields", form("name", "Site", "field_type", "5")).at("id"))
	for link, ok := range map[string]bool{
		"https://example.com": true, "http://example.com:8080/a?b=c#d": true, "https://bücher.example/": true, "https://[2001:db8::1]/x": true, "http://localhost/x": true, "http://192.0.2.1": true,
		"": false, "example.com": false, "ftp://example.com": false, "https://example": false, "https://exa mple.com": false, "https://-a.example": false, "https://example.com@evil.example/": false, "https://example.com/\nx": false, "https://example.com:99999": false,
		"https://example.com/" + strings.Repeat("a", 2048): false,
	} {
		status := 400
		if ok {
			status = 200
		}
		ada.zulip(status, "PATCH", "/users/me/profile_data", form("data", fmt.Sprintf(`[{"id":%s,"value":%q}]`, field, link)))
	}
}

// An account elsewhere must not lead to another site.
func TestAccountsElsewhere(t *testing.T) {
	t.Parallel()
	_, ada, _, _, _ := newPeopleSite(t)
	for _, one := range []struct{ data, good, bad string }{
		{`{"subtype":"mastodon"}`, "https://social.example/@ada", "javascript:alert(1)"},
		{`{"subtype":"medium"}`, "ada-b", "evil.example/"},
		{`{"subtype":"custom","url_pattern":"https://%(username)s.example.com/a"}`, "ada", "evil.example#"},
		{`{"subtype":"custom","url_pattern":"https://example.%(username)s"}`, "com", "evil.example?"},
		{`{"subtype":"github"}`, "../ada", ""},
		{`{"subtype":"discord"}`, "ada#1", ""},
	} {
		field := fmt.Sprint(ada.zulip(200, "POST", "/realm/profile_fields", form("name", one.data[:20]+one.good, "field_type", "7", "field_data", one.data)).at("id"))
		say := func(value string) string { return form("data", fmt.Sprintf(`[{"id":%s,"value":%q}]`, field, value)) }
		ada.zulip(200, "PATCH", "/users/me/profile_data", say(one.good))
		if one.bad != "" {
			ada.zulip(400, "PATCH", "/users/me/profile_data", say(one.bad))
		}
	}
}
