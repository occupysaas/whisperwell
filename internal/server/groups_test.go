package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

const (
	groupPath  = "/whisperwell/1/group"
	userGroups = "/user_groups"
)

// systemGroup is the ID of a group that follows from the roles.
func (s *site) systemGroup(name string) string {
	s.t.Helper()
	return s.one("SELECT group_id::text FROM groups WHERE name = $1", "role:"+name)
}

// groupsOf names the groups of a person that don't follow from a role.
func (s *site) groupsOf(id string) string {
	s.t.Helper()
	return s.one(`SELECT coalesce(string_agg(g.name, ', ' ORDER BY g.name), '')
		FROM group_people p JOIN groups g USING (group_id) WHERE p.user_id = $1 AND NOT g.system AND g.name IS NOT NULL`, id)
}

// newGroup makes a group that c manages. more is added to the form.
func (s *site) newGroup(c *client, name string, more ...string) string {
	s.t.Helper()
	form := append([]string{"name=" + url.QueryEscape(name), "description=", "members=[]"}, more...)
	return number(c.zulip(200, "POST", userGroups+"/create", strings.Join(form, "&")).at("group_id"))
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

func form(pairs ...string) string {
	v := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		v.Set(pairs[i], pairs[i+1])
	}
	return v.Encode()
}

// Each role is in the groups that Zulip gives it, and nobody who is deactivated is
// in any.
func TestRolesInSystemGroups(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	names := []string{"nobody", "owners", "administrators", "moderators", "fullmembers", "members", "everyone", "internet"}
	for _, role := range []struct {
		role  int
		first int // the narrowest group
	}{{100, 1}, {200, 2}, {300, 3}, {400, 4}, {600, 6}} {
		id := s.addUser(fmt.Sprintf("role%d@example.com", role.role), fmt.Sprint("Role ", role.role), auth.Member)
		s.exec("UPDATE users SET role = $1 WHERE user_id = $2", role.role, id)
		for i, name := range names {
			is := func() string { return s.one("SELECT is_in_group($1, $2)::text", id, s.systemGroup(name)) }
			equal(t, fmt.Sprint(role.role, " in ", name), is(), fmt.Sprint(i >= role.first))
			s.exec("UPDATE users SET active = false WHERE user_id = $1", id)
			equal(t, fmt.Sprint(role.role, " deactivated in ", name), is(), "false")
			s.exec("UPDATE users SET active = true WHERE user_id = $1", id)
		}
	}
}

// What each setting allows, for someone who has only that one.
func TestWhatGroupSettingsAllow(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	other := s.newGroup(ada, "Other")
	nobody := s.systemGroup("nobody")
	settings := []string{"can_add_members_group", "can_join_group", "can_leave_group", "can_manage_group", "can_mention_group", "can_remove_members_group"}
	actions := []struct{ name, method, path, form, before, allowed string }{
		{"join", "POST", "/members", "add=[" + noamID + "]", "DELETE FROM group_members WHERE group_id = $1", "can_add_members_group can_join_group can_manage_group"},
		{"add another", "POST", "/members", "add=[" + s.mei + "]", "DELETE FROM group_members WHERE group_id = $1", "can_add_members_group can_manage_group"},
		{"leave", "POST", "/members", "delete=[" + noamID + "]", "INSERT INTO group_members SELECT $1, user_id FROM users ON CONFLICT DO NOTHING", "can_leave_group can_manage_group can_remove_members_group"},
		{"remove another", "POST", "/members", "delete=[" + s.mei + "]", "INSERT INTO group_members SELECT $1, user_id FROM users ON CONFLICT DO NOTHING", "can_manage_group can_remove_members_group"},
		{"put a group in", "POST", "/subgroups", "add=[" + other + "]", "DELETE FROM group_groups WHERE group_id = $1", "can_add_members_group can_manage_group"},
		{"take a group out", "POST", "/subgroups", "delete=[" + other + "]", "INSERT INTO group_groups SELECT $1, " + other + " ON CONFLICT DO NOTHING", "can_manage_group"},
		{"describe", "PATCH", "", "description=x", "SELECT $1::bigint", "can_manage_group"},
		{"deactivate", "POST", "/deactivate", "", "SELECT $1::bigint", "can_manage_group"},
	}
	for _, has := range settings {
		more := []string{}
		for _, name := range settings {
			value := nobody
			if name == has {
				value = `{"direct_members":[` + noamID + `],"direct_subgroups":[]}`
			}
			more = append(more, name+"="+url.QueryEscape(value))
		}
		id := s.newGroup(ada, "With "+has, more...)
		for _, a := range actions {
			for _, role := range []string{"400", "600"} { // the same person as a guest may do nothing
				s.exec("UPDATE users SET role = "+role+" WHERE user_id = $1", noamID)
				s.exec(a.before, id)
				status := 400
				if role == "400" && strings.Contains(a.allowed, has) {
					status = 200
				}
				t.Log(has, a.name, role)
				noam.zulip(status, a.method, userGroups+"/"+id+a.path, a.form)
				s.exec("UPDATE groups SET deactivated = false WHERE group_id = $1", id)
			}
		}
		s.exec("UPDATE users SET role = 400 WHERE user_id = $1", noamID)
		mei.zulip(400, "PATCH", userGroups+"/"+id, "description=x")
		ada.zulip(200, "PATCH", userGroups+"/"+id, "description=x") // owners manage all
	}
}

// A setting that names a group also means those in the groups inside it.
func TestSettingsReachInside(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, noamID := newPeopleSite(t)
	inner := s.newGroup(ada, "Inner", "members=["+noamID+"]")
	outer := s.newGroup(ada, "Outer", "subgroups=["+inner+"]")
	id := s.newGroup(ada, "Crew", "can_manage_group="+outer)
	noam.zulip(200, "PATCH", userGroups+"/"+id, "description=x")
	ada.zulip(200, "POST", userGroups+"/"+outer+"/subgroups", "delete=["+inner+"]")
	noam.zulip(400, "PATCH", userGroups+"/"+id, "description=y")
}

// Two changes that are fine alone would make a circle together.
func TestNoCircleFromTwoChanges(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	for i := range 8 {
		a, b := s.newGroup(ada, fmt.Sprint("A", i)), s.newGroup(ada, fmt.Sprint("B", i))
		var wait sync.WaitGroup
		status := make([]int, 2)
		for n, pair := range [][2]string{{a, b}, {b, a}} {
			wait.Go(func() {
				status[n], _ = ada.send("POST", "/json"+userGroups+"/"+pair[0]+"/subgroups", "add=["+pair[1]+"]")
			})
		}
		wait.Wait()
		equal(t, "one works", status[0]+status[1], 600)
	}
}

// Old values leave nothing behind, and the history says what a setting was and is.
func TestGroupHistory(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	inner := s.newGroup(ada, "Inner")
	id := s.newGroup(ada, "Crew", "members=["+noamID+"]")
	nameless := func() string { return s.one("SELECT count(*)::text FROM groups WHERE name IS NULL") }
	before := nameless()
	for _, value := range []string{noamID, s.mei} {
		ada.zulip(200, "PATCH", userGroups+"/"+id, form("can_manage_group", `{"new":{"direct_members":[`+value+`],"direct_subgroups":[`+inner+`]}}`))
	}
	equal(t, "groups without names", nameless(), before)
	ada.zulip(200, "PATCH", userGroups+"/"+id, "description=About")
	ada.zulip(200, "POST", userGroups+"/"+id+"/subgroups", "add=["+inner+"]")
	ada.zulip(200, "POST", userGroups+"/"+id+"/subgroups", "delete=["+inner+"]")
	ada.zulip(400, "POST", userGroups+"/"+inner+"/deactivate", "") // a setting names it
	ada.zulip(200, "POST", userGroups+"/"+id+"/deactivate", "")
	ada.zulip(200, "PATCH", userGroups+"/"+id, "deactivated=false")
	equal(t, "history", s.one("SELECT string_agg(object_type || ' ' || action || ' ' || object_name, ', ' ORDER BY id) FROM audit_entries WHERE object_type LIKE 'group%'"),
		"groups created Inner, groups created Crew, group_members added Crew, groups changed Crew, groups changed Crew, groups changed Crew, group_groups added Crew, group_groups removed Crew, groups disabled Crew, groups enabled Crew")
	last := s.one("SELECT changes::text FROM audit_entries WHERE object_type = 'groups' AND changes::text LIKE '%can_manage_group%' AND action = 'changed' ORDER BY id DESC LIMIT 1")
	for _, want := range []string{"people " + noamID + ", groups " + inner, "people " + s.mei + ", groups " + inner} {
		if !strings.Contains(last, want) {
			t.Errorf("history = %s, want %q in it", last, want)
		}
	}
}

func TestPageOfGroupMembers(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	id := s.newGroup(ada, "Crew", "members=["+noamID+","+s.mei+"]")
	page := ada.want(200, "GET", groupPath+"/"+id+"/member?maxResults=1", "")
	equal(t, "first", page.people(), "Mei Tanaka")
	equal(t, "total", page.at("total"), 2.0)
	equal(t, "by role", ada.want(200, "GET", groupPath+"/"+s.systemGroup("owners")+"/member", "").people(), "Ada Bello")
	mei.want(403, "GET", groupPath+"/"+id+"/member", "")
	nameless := s.one("SELECT min(group_id)::text FROM groups WHERE name IS NULL")
	for _, missing := range []string{"999", "x", nameless} {
		ada.want(404, "GET", groupPath+"/"+missing+"/member", "")
	}
	// Someone who comes back is where they were.
	s.deactivate(noamID)
	equal(t, "without the deactivated", ada.want(200, "GET", groupPath+"/"+id+"/member", "").people(), "Mei Tanaka")
	s.exec("UPDATE users SET active = true WHERE user_id = $1", noamID)
	equal(t, "back", s.groupsOf(noamID), "Crew")
}

// Only someone who manages a group connects it to a provider, changes that, or
// ends it. An administrator who could would get into every group that way.
func TestWhoConnectsGroups(t *testing.T) {
	s, ada, mei, noam, noamID := newPeopleSite(t)
	ines := s.addUser("ines@example.com", "Ines Prado", auth.Member)
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1", ines)
	admin := s.signIn("ines@example.com")
	hers := s.newGroup(mei, "Hers", "members=["+noamID+"]")
	own := s.newGroup(admin, "Own", "members=["+noamID+"]")

	admin.want(403, "PUT", settingsPath, mapped("Team", hers))
	equal(t, "still in both", s.groupsOf(noamID), "Hers, Own")
	admin.want(400, "PUT", settingsPath, mapped("Team", own)) // didn't say that it knows who leaves
	equal(t, "nobody left", s.groupsOf(noamID), "Hers, Own")
	admin.want(204, "PUT", settingsPath, warned(own, "Team", own))
	equal(t, "emptied", s.groupsOf(noamID), "Hers")
	ada.want(204, "PUT", settingsPath, warned(hers, "Team", own, "Team", hers))
	equal(t, "both emptied", s.groupsOf(noamID), "")
	s.exec("INSERT INTO group_members VALUES ($1, $2), ($3, $2)", own, noamID, hers)

	admin.want(403, "PUT", settingsPath, mapped("Team", own))                             // would end Hers
	admin.want(403, "PUT", settingsPath, mapped("Team", own, "Team", hers, "More", hers)) // would let more in
	admin.want(204, "PUT", settingsPath, mapped("Team", own, "Team", hers, "More", own))
	equal(t, "another name empties nothing", s.groupsOf(noamID), "Hers, Own")
	admin.want(204, "PUT", settingsPath, admins(`"Root"`)) // the rest is still theirs
	admin.want(400, "PUT", settingsPath, mapped("Team", own, "Team", hers))
	admin.want(204, "PUT", settingsPath, warned(own, "Team", own, "Team", hers))
	equal(t, "losing a name empties", s.groupsOf(noamID), "Hers")
	s.exec("INSERT INTO group_members VALUES ($1, $2)", own, noamID)

	// Nobody changes a connected group by hand, not even its managers.
	for _, change := range []string{"add=[" + s.ada + "]", "delete=[" + noamID + "]", "add_subgroups=[" + own + "]"} {
		ada.zulip(400, "POST", userGroups+"/"+hers+"/members", change)
	}
	noam.zulip(400, "POST", userGroups+"/"+hers+"/members", "delete=["+noamID+"]")
	ada.zulip(400, "POST", userGroups+"/"+hers+"/deactivate", "")
	ada.zulip(200, "PATCH", userGroups+"/"+hers, "name=Renamed")
	ada.want(204, "PUT", settingsPath, mapped())
	equal(t, "ending it leaves the people", s.groupsOf(noamID), "Own, Renamed")

	// Someone who is deactivated would come back to the group, so they count too.
	away := s.newGroup(ada, "Away", "members=["+noamID+"]")
	s.deactivate(noamID)
	ada.want(400, "PUT", settingsPath, mapped("Team", away))
	ada.want(204, "PUT", settingsPath, warned(away, "Team", away))
	s.exec("UPDATE users SET active = true WHERE user_id = $1", noamID)
	equal(t, "not back in it", s.groupsOf(noamID), "Own, Renamed")
	ada.want(204, "PUT", settingsPath, mapped())

	// Groups that can't be connected.
	outer := s.newGroup(ada, "Outer", "subgroups=["+own+"]")
	gone := s.newGroup(ada, "Gone")
	ada.zulip(200, "POST", userGroups+"/"+gone+"/deactivate", "")
	nameless := s.one("SELECT min(group_id)::text FROM groups WHERE name IS NULL")
	for _, bad := range []string{outer, gone, nameless, s.systemGroup("everyone"), "999"} {
		ada.want(400, "PUT", settingsPath, mapped("Team", bad))
	}
}

// A deactivated group gives nobody a right, also inside one that came back.
func TestDeactivatedGroupsGiveNothing(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, noamID := newPeopleSite(t)
	b := s.newGroup(ada, "B", "members=["+noamID+"]")
	a := s.newGroup(ada, "A", "subgroups=["+b+"]", "can_manage_group="+b)
	for _, id := range []string{a, b} {
		ada.zulip(200, "POST", userGroups+"/"+id+"/deactivate", "")
	}
	ada.zulip(200, "PATCH", userGroups+"/"+a, "deactivated=false")
	noam.zulip(400, "PATCH", userGroups+"/"+a, "description=x")
	equal(t, "in A", s.one("SELECT is_in_group($1, $2)::text", noamID, a), "false")
	equal(t, "members of A", len(ada.zulip(200, "GET", userGroups+"/"+a+"/members", "").at("members").([]any)), 0)
	ada.zulip(400, "POST", userGroups+"/"+b+"/subgroups", "add=["+a+"]") // still a circle
	ada.zulip(200, "PATCH", userGroups+"/"+b, "deactivated=false")
	noam.zulip(200, "PATCH", userGroups+"/"+a, "description=x")
}

// The only one who managed a group is gone. The page sends back what it was told.
func TestSettingOfSomeoneDeactivated(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, noamID := newPeopleSite(t)
	id := s.newGroup(noam, "Crew")
	s.deactivate(noamID)
	ada.zulip(200, "PATCH", userGroups+"/"+id, form("can_manage_group", `{"new":{"direct_members":[`+s.mei+`],"direct_subgroups":[]},"old":{"direct_members":[],"direct_subgroups":[]}}`))
}

// A group's name can't look like a list of people, which would hide the change.
func TestHistoryOfLookalikeSetting(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	fake := s.newGroup(ada, "people "+noamID+", groups -")
	id := s.newGroup(ada, "Crew", form("can_join_group", `{"direct_members":[`+noamID+`],"direct_subgroups":[]}`))
	before := s.count("SELECT count(*) FROM audit_entries")
	ada.zulip(200, "PATCH", userGroups+"/"+id, form("can_join_group", `{"new":`+fake+`}`))
	equal(t, "entries", s.count("SELECT count(*) FROM audit_entries"), before+1)
}

// Changing one setting twice at once keeps one of the values, whole.
func TestTwoChangesOfOneSetting(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	id := s.newGroup(ada, "Crew")
	var wait sync.WaitGroup
	for _, who := range []string{noamID, s.mei} {
		wait.Go(func() {
			_, _ = ada.send("PATCH", "/json"+userGroups+"/"+id, form("can_join_group", `{"new":{"direct_members":[`+who+`],"direct_subgroups":[]}}`))
		})
	}
	wait.Wait()
	equal(t, "groups without names", s.one("SELECT count(*)::text FROM groups WHERE name IS NULL"), "3") // add, manage and join
	list := ada.zulip(200, "GET", userGroups, "")
	last := list.at("user_groups").([]any)
	value, _ := json.Marshal(last[len(last)-1].(map[string]any)["can_join_group"].(map[string]any)["direct_members"])
	if got := string(value); got != "["+noamID+"]" && got != "["+s.mei+"]" {
		t.Errorf("can_join_group has %s", got)
	}
}
