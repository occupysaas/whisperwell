package server

import (
	"fmt"
	"testing"

	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
)

const permissionsPath = "/whisperwell/1/permissions"

// permission returns a permission as the page sees it.
func (c *client) permission(p access.Permission) map[string]any {
	c.site.t.Helper()
	for _, one := range c.want(200, "GET", permissionsPath, "").at("permissions").([]any) {
		if found := one.(map[string]any); found["name"] == string(p) {
			return found
		}
	}
	c.site.t.Fatalf("%s is missing", p)
	return nil
}

// permit gives a permission to whoever a value names, and wants this status.
func (c *client) permit(status int, p access.Permission, value string) {
	c.site.t.Helper()
	old := c.site.one("SELECT CASE WHEN v.name IS NOT NULL THEN to_jsonb(v.group_id) ELSE jsonb_build_object('direct_members', ARRAY(SELECT user_id FROM group_people WHERE group_id = v.group_id),"+
		" 'direct_subgroups', ARRAY(SELECT inside FROM group_groups WHERE group_id = v.group_id)) END::text FROM permissions p JOIN groups v ON v.group_id = (to_jsonb(p)->>$1)::bigint", string(p))
	c.want(status, "PUT", permissionsPath+"/"+string(p), `{"new":`+value+`,"old":`+old+`}`)
}

// Each permission on what asks for it: with the group of a role, by name, through a
// group in a group, and not at all.
func TestPermissions(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	withMail(s)
	inner := s.newGroup(ada, "Inner")
	ada.zulip(200, "POST", userGroups+"/"+inner+"/members", form("add", "["+s.mei+"]"))
	outer := s.newGroup(ada, "Outer", "subgroups=["+inner+"]")
	managed := s.newGroup(ada, "Managed")
	s.newChannel(ada, "Open")
	own := s.newChannel(ada, "Own", "can_administer_channel_group", onlyPerson(s.mei))
	n := 0
	for _, one := range []struct {
		permission access.Permission
		try        func(c *client, status int)
	}{
		{access.CreatePublicChannel, func(c *client, status int) {
			c.zulip(status, "POST", "/channels/create", form("name", fmt.Sprint("public ", n), "subscribers", "[]"))
		}},
		{access.CreatePrivateChannel, func(c *client, status int) {
			c.zulip(status, "POST", "/channels/create", form("name", fmt.Sprint("private ", n), "subscribers", "[]", "invite_only", "true"))
		}},
		{access.AddCustomEmoji, func(c *client, status int) { c.emoji(status, fmt.Sprint("emoji", n)) }},
		{access.CreateBots, func(c *client, status int) {
			c.zulip(status, "POST", "/bots", form("short_name", fmt.Sprint("b", n), "full_name", fmt.Sprint("b", n)))
		}},
		{access.AddToChannels, func(c *client, status int) {
			c.zulip(status, "POST", "/users/me/subscriptions", form("subscriptions", `[{"name":"Open"}]`, "principals", "["+s.ada+"]"))
		}},
		{access.SetTopicsPolicy, func(c *client, status int) {
			c.zulip(status, "PATCH", "/streams/"+own, form("topics_policy", []string{"disable_empty_topic", "allow_empty_topic"}[n%2]))
		}},
		{access.SetDeletePolicy, func(c *client, status int) {
			c.zulip(status, "PATCH", "/streams/"+own, form("can_delete_own_message_group", newValue([]string{s.systemGroup("members"), s.systemGroup("everyone")}[n%2])))
		}},
		{access.Invite, func(c *client, status int) { c.invite(status, fmt.Sprintf("p%d@example.com", n)) }},
		{access.InviteSeveral, func(c *client, status int) { c.zulip(status, "POST", invites+"/multiuse", "stream_ids=[]") }},
		{access.CreateGroups, func(c *client, status int) {
			c.zulip(status, "POST", userGroups+"/create", form("name", fmt.Sprint("group ", n), "description", "", "members", "[]"))
		}},
		{access.ManageAllGroups, func(c *client, status int) {
			c.zulip(status, "PATCH", userGroups+"/"+managed, form("description", fmt.Sprint(n)))
		}},
	} {
		for _, value := range []struct {
			who string
			may bool
		}{
			{s.systemGroup("owners"), false}, {onlyPerson(s.mei), true}, {onlyPerson(noamID), false}, {outer, true},
			{`{"direct_members":[],"direct_subgroups":[` + inner + `,` + managed + `]}`, true}, {managed, false}, {s.systemGroup("members"), true},
		} {
			ada.permit(204, one.permission, value.who)
			status := 400
			if value.may {
				status = 200
			}
			n++
			one.try(mei, status)
		}
		ada.permit(204, one.permission, s.systemGroup("owners"))
	}
	noam.want(403, "GET", permissionsPath, "")
	equal(t, "groups left behind", s.count("SELECT count(*) FROM groups g WHERE name IS NULL AND NOT EXISTS (SELECT FROM permissions p, jsonb_each(to_jsonb(p)) v WHERE v.key <> 'id' AND v.value = to_jsonb(g.group_id))"+
		" AND NOT EXISTS (SELECT FROM groups o, jsonb_each(to_jsonb(o)) v WHERE v.key LIKE 'can\\_%' AND v.value = to_jsonb(g.group_id))"+
		" AND NOT EXISTS (SELECT FROM channels c, jsonb_each(to_jsonb(c)) v WHERE v.key LIKE 'can\\_%' AND v.value = to_jsonb(g.group_id))"), 0)
	equal(t, "in the history", s.count("SELECT count(*) FROM audit_entries WHERE object_type = 'permissions'") > 0, true)
}

// A permission that nobody has is still not needed for one's own channel, and
// administrators keep the two about policies.
func TestPermissionsBesideOthers(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	ines := s.signIn("ines@example.com")
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	nobody := s.systemGroup("nobody")
	for _, p := range []access.Permission{access.AddToChannels, access.SetTopicsPolicy, access.SetDeletePolicy} {
		ada.permit(204, p, nobody)
	}
	ada.permit(204, access.CreatePublicChannel, s.systemGroup("owners"))
	own := s.newChannel(ada, "Own", "can_administer_channel_group", onlyPerson(s.mei))
	named := s.newChannel(ada, "Named", "can_add_subscribers_group", onlyPerson(s.mei))
	s.newChannel(ada, "Other")
	add := func(status int, name string) {
		t.Helper()
		mei.zulip(status, "POST", "/users/me/subscriptions", form("subscriptions", `[{"name":"`+name+`"}]`, "principals", "["+noamID+"]"))
	}
	add(200, "Own")
	add(200, "Named")
	add(400, "Other")
	equal(t, "in both", s.isIn(own, noamID) && s.isIn(named, noamID), true)
	ines.zulip(200, "PATCH", "/streams/"+own, form("topics_policy", "disable_empty_topic", "can_delete_own_message_group", newValue(s.systemGroup("everyone"))))
	s.newChannel(ada, "Hidden", "invite_only", "true")
	for _, name := range []string{"New", "Hidden"} {
		equal(t, "whether the name is free", mei.zulip(400, "POST", "/channels/create", form("name", name, "subscribers", "[]")).at("msg"), "Insufficient permission")
	}
	ines.zulip(400, "POST", "/channels/create", form("name", "New", "subscribers", "[]"))

	// Naming a guest gives them only what Zulip lets a guest have.
	for _, rule := range access.Rules {
		ada.permit(204, rule.Permission, `{"direct_members":[`+guestID+`],"direct_subgroups":[]}`)
		equal(t, "guest has "+string(rule.Permission), s.one("SELECT has_permission($1, $2)::text", guestID, string(rule.Permission)), fmt.Sprint(rule.Everyone))
	}
	equal(t, "no such permission", s.one("SELECT has_permission($1, 'can_fly')::text", s.ada), "false")
	s.exec("UPDATE users SET active = false WHERE user_id = $1", s.ada)
	equal(t, "turned off", s.one("SELECT has_permission($1, 'can_set_topics_policy_group')::text", s.ada), "false")
}

func TestWhoChangesPermissions(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	inesID := s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	ines := s.signIn("ines@example.com")
	members, everyone, nobody := s.systemGroup("members"), s.systemGroup("everyone"), s.systemGroup("nobody")
	for _, rule := range access.Rules {
		mei.permit(403, rule.Permission, onlyPerson(s.mei))
		status := 204
		if rule.Owners {
			status = 403
		}
		ines.permit(status, rule.Permission, onlyPerson(inesID))
		ada.permit(204, rule.Permission, members)
		allowed := func(ok bool) int {
			if ok {
				return 204
			}
			return 400
		}
		ada.permit(allowed(rule.Everyone), rule.Permission, everyone)
		ada.permit(allowed(!rule.Somebody), rule.Permission, nobody)
		ada.permit(allowed(!rule.Somebody), rule.Permission, `{"direct_members":[],"direct_subgroups":[]}`)
		ada.permit(400, rule.Permission, s.systemGroup("internet"))
		shown := ada.permission(rule.Permission)
		equal(t, "owners", shown["owners"], rule.Owners)
		equal(t, "everyone", shown["everyone"], rule.Everyone)
		equal(t, "nobody", shown["nobody"], !rule.Somebody)
	}
	path := permissionsPath + "/can_create_groups"
	ada.want(409, "PUT", path, `{"new":`+members+`,"old":`+everyone+`}`)
	ada.want(400, "PUT", path, `{"new":`+members+`}`)
	ada.want(404, "PUT", permissionsPath+"/id", `{"new":`+members+`,"old":1}`)
	s.anonymous().want(401, "GET", permissionsPath, "")
}

// A group that a permission names is in use, also inside a list.
func TestGroupOfAPermission(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	leads := s.newGroup(ada, "Team leads")
	for _, value := range []string{leads, `{"direct_members":[` + s.ada + `],"direct_subgroups":[` + leads + `]}`} {
		ada.permit(204, access.CreateGroups, value)
		r := ada.zulip(400, "POST", userGroups+"/"+leads+"/deactivate", "")
		equal(t, "what uses it", fmt.Sprint(r.at("objections")), "[map[settings:[can_create_groups] type:realm]]")
	}
	ada.permit(204, access.CreateGroups, s.systemGroup("members"))
	ada.zulip(200, "POST", userGroups+"/"+leads+"/deactivate", "")
}

// Whoever loses the permission can't use what they made with it, and nobody gets
// a link that they couldn't make.
func TestInvitationsNeedPermission(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	withMail(s)
	s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	ines := s.signIn("ines@example.com")
	ada.permit(204, access.InviteSeveral, onlyPerson(s.mei))
	token := joinToken.FindStringSubmatch(mei.zulip(200, "POST", invites+"/multiuse", "stream_ids=[]").at("invite_link").(string))[1]
	s.anonymous().want(200, "POST", lookPath, holding(token))
	several := s.one("SELECT max(invitation_id)::text FROM invitations")
	link := func(c *client) any {
		return c.zulip(200, "GET", invites, "").at("invites").([]any)[0].(map[string]any)["link_url"]
	}
	equal(t, "its maker sees the link", link(mei) != nil, true)
	equal(t, "an administrator without the permission", link(ines), nil)
	ines.want(409, "POST", "/whisperwell/1/invitation/"+several+"/link", "")
	ada.permit(204, access.InviteSeveral, s.systemGroup("nobody"))
	s.anonymous().want(400, "POST", lookPath, holding(token))
	equal(t, "without the permission", link(mei), nil)
	ada.permit(204, access.InviteSeveral, onlyPerson(s.mei))
	s.anonymous().want(200, "POST", lookPath, holding(token))
	ada.permit(204, access.InviteSeveral, s.systemGroup("nobody"))
	mei.zulip(200, "DELETE", invites+"/multiuse/"+several, "")

	mei.invite(200, "kim@example.com")
	id := s.invitation("kim@example.com")
	token = ada.copyLink(id)
	ada.permit(204, access.Invite, s.systemGroup("owners"))
	s.anonymous().want(400, "POST", lookPath, holding(token))
	ines.want(409, "POST", "/whisperwell/1/invitation/"+id+"/link", "")
	s.exec("UPDATE invitation_emails SET sent_at = sent_at - interval '6 minutes'")
	equal(t, "one that isn't there", mei.zulip(400, "POST", invites+"/999999/resend", "").at("msg"), "Insufficient permission")
	equal(t, "sending again", mei.zulip(400, "POST", invites+"/"+id+"/resend", "").at("msg"), "Insufficient permission")
	ines.zulip(400, "POST", invites+"/"+id+"/resend", "")
	mei.zulip(200, "DELETE", invites+"/"+id, "")
}

// Some of the organization's permissions are never a guest's, whatever group a guest is in.
// A channel can give them these for itself.
func TestGuestsAndMessages(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	id := s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	helpers := s.newGroup(ada, "Helpers")
	ada.zulip(200, "POST", userGroups+"/"+helpers+"/members", form("add", "["+id+"]"))
	open, other, hidden := s.newChannel(ada, "Open"), s.newChannel(ada, "Other"), s.newChannel(ada, "Hidden")
	s.putIn(open, s.ada, id)
	s.putIn(other, s.ada, id)
	ada.zulip(200, "PATCH", "/realm", form("can_delete_any_message_group", newValue(helpers), "can_move_messages_between_channels_group", newValue(helpers)))
	for _, name := range []string{"can_delete_any_message_group", "can_move_messages_between_channels_group"} {
		ada.zulip(400, "PATCH", "/realm", form(name, newValue(s.systemGroup("everyone"))))
	}
	path := "/messages/" + ada.say(open, "Plan", "hello")
	guest.refused("You don't have permission to delete this message", "DELETE", path, "")
	guest.refused("You don't have permission to move this message", "PATCH", path, form("stream_id", other))

	ada.zulip(200, "PATCH", "/streams/"+open, form("can_delete_any_message_group", newValue(helpers), "can_move_messages_out_of_channel_group", newValue(helpers)))
	guest.zulip(200, "PATCH", path, form("stream_id", other))
	guest.zulip(200, "DELETE", "/messages/"+ada.say(open, "Plan", "hello"), "")

	ada.zulip(200, "PATCH", "/streams/"+hidden, form("can_delete_any_message_group", newValue(helpers)))
	s.putIn(hidden, s.ada)
	guest.refused("Invalid message(s)", "DELETE", "/messages/"+ada.say(hidden, "Plan", "hello"), "")
}
