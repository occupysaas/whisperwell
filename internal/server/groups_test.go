package server

import (
	"strings"
	"testing"
)

const groupPath = "/whisperwell/1/group"

// everyone is the ID of the built-in group with all active people.
func (s *site) everyone() string {
	s.t.Helper()
	return s.one("SELECT group_id::text FROM groups WHERE name = 'Everyone'")
}

// groupsOf names the groups of a person that aren't built in.
func (s *site) groupsOf(id string) string {
	s.t.Helper()
	return s.one(`SELECT coalesce(string_agg(g.name, ', ' ORDER BY g.name), '')
		FROM group_people p JOIN groups g USING (group_id) WHERE p.user_id = $1 AND g.built_in IS NULL`, id)
}

// people names those on a page.
func (r reply) people() string {
	r.t.Helper()
	var names []string
	for i := range r.at("values").([]any) {
		names = append(names, r.at("values", i, "user", "displayName").(string))
	}
	return strings.Join(names, ", ")
}

func TestManageGroups(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	everyone := s.everyone()

	made := ada.want(201, "POST", groupPath, `{"name":" Support "}`)
	id := number(made.at("groupId"))
	equal(t, "trimmed", made.at("name"), "Support")
	for _, bad := range []string{`{}`, `{"name":" "}`, `{"name":"support"}`, `{"name":"a\u0000"}`, `{"name":"` + strings.Repeat("a", 256) + `"}`} {
		ada.want(400, "POST", groupPath, bad)
	}
	members := groupPath + "/" + id + "/member"
	ada.want(204, "PUT", members+"/"+noamID, "")
	ada.want(204, "PUT", members+"/"+noamID, "") // again changes nothing
	for _, missing := range [][2]string{
		{"PUT", members + "/999"}, {"PUT", members + "/x"}, {"DELETE", members + "/" + s.mei},
		{"PUT", groupPath + "/999/member/" + noamID}, {"GET", groupPath + "/999/member"}, {"DELETE", groupPath + "/x"},
	} {
		ada.want(404, missing[0], missing[1], "")
	}

	// Nobody changes a built-in group.
	for _, change := range [][3]string{
		{"PUT", groupPath + "/" + id, `{"name":"Mine"}`},
		{"DELETE", groupPath + "/" + id, ""},
		{"PUT", members + "/" + s.mei, ""},
		{"DELETE", members + "/" + noamID, ""},
	} {
		ada.want(400, change[0], strings.Replace(change[1], "/"+id, "/"+everyone, 1), change[2])
		mei.want(403, change[0], change[1], change[2])
	}

	ada.want(204, "PUT", groupPath+"/"+id, `{"name":"Helpers"}`)
	ada.want(204, "PUT", groupPath+"/"+id, `{"name":"HELPERS"}`)
	ada.want(400, "PUT", groupPath+"/"+id, `{"name":"EVERYONE"}`)
	all := ada.want(200, "GET", groupPath, "")
	equal(t, "names", all.texts(all.body, "name"), "Administrators, Everyone, HELPERS")
	equal(t, "members", all.texts(all.body, "members"), "1, 3, 1")
	equal(t, "built in", all.texts(all.body, "builtIn"), "true, true, false")
	page := ada.want(200, "GET", groupPath+"/"+everyone+"/member?maxResults=2", "")
	equal(t, "everyone", page.people(), "Ada Bello, Mei Tanaka")
	equal(t, "total", page.at("total"), 3.0)

	// Inactive people don't count, but can be removed and come back.
	s.deactivate(noamID)
	equal(t, "active", ada.want(200, "GET", groupPath, "").at(2, "members"), 0.0)
	equal(t, "listed", ada.want(200, "GET", members, "").people(), "Noam Levy")
	ada.want(204, "DELETE", members+"/"+noamID, "")
	ada.want(404, "DELETE", members+"/"+noamID, "")
	ada.want(204, "DELETE", groupPath+"/"+id, "")
	ada.want(404, "DELETE", groupPath+"/"+id, "")
}
