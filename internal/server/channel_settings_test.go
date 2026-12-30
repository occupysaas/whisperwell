package server

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

func onlyPerson(id string) string {
	return `{"direct_members":[` + id + `],"direct_subgroups":[]}`
}

func newValue(value string) string { return `{"new":` + value + `}` }

// Who may change a channel, and what they get to know if they may not.
func TestWhoChangesAChannel(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	add := func(name string, role auth.Role) (string, *client) {
		id := s.addUser(name+"@example.com", name, role)
		return id, s.signIn(name + "@example.com")
	}
	_, admin := add("admin", auth.Administrator)
	_, moderator := add("moderator", auth.Moderator)
	_, member := add("member", auth.Member)
	insideID, inside := add("inside", auth.Member)
	guestID, guest := add("guest", auth.Guest)
	managerID, manager := add("manager", auth.Member)
	rights := []string{"can_administer_channel_group", `{"direct_members":[` + managerID + `,` + guestID + `],"direct_subgroups":[]}`}
	public := s.newChannel(ada, "Public", rights...)
	private := s.newChannel(ada, "Private", append(rights, "invite_only", "true")...)
	s.putIn(public, insideID)
	s.putIn(private, insideID)
	const hidden, refused, may = "Invalid channel ID", "You do not have permission to administer this channel.", ""
	for i, who := range []struct {
		c               *client
		public, private string
	}{{admin, may, may}, {moderator, refused, hidden}, {member, refused, hidden}, {inside, refused, refused}, {guest, hidden, hidden}, {manager, may, may}} {
		for channel, want := range map[string]string{public: who.public, private: who.private} {
			for _, archived := range []bool{false, true} {
				s.exec("UPDATE channels SET archived = $2 WHERE channel_id = $1", channel, archived)
				status := 400
				if want == may {
					status = 200
				}
				r := who.c.zulip(status, "PATCH", "/streams/"+channel, form("description", fmt.Sprint("by ", i, archived)))
				if want != may {
					equal(t, "the answer", r.at("msg"), want)
					equal(t, "archiving", who.c.zulip(400, "DELETE", "/streams/"+channel, "").at("msg"), want)
				}
			}
		}
	}
}

func TestChangeChannel(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	id := s.newChannel(mei, "Lunch", "subscribers", "["+s.mei+"]")
	path := "/streams/" + id
	s.newChannel(ada, "Taken")
	members, everybody, admins := s.systemGroup("members"), s.systemGroup("everyone"), s.systemGroup("administrators")
	mei.zulip(200, "PATCH", path, form("new_name", " LUNCH ", "description", "Where\nto eat", "topics_policy", "disable_empty_topic",
		"can_send_message_group", newValue(admins)))
	shown := noam.zulip(200, "GET", path, "")
	equal(t, "name", shown.at("stream", "name"), "LUNCH")
	equal(t, "description", shown.at("stream", "description"), "Where to eat")
	equal(t, "announcements", shown.at("stream", "is_announcement_only"), true)

	// Nothing of a request with a mistake is saved, wherever the mistake is.
	for _, wrong := range []struct {
		message string
		c       *client
		form    string
	}{
		{"Channel already has that name.", mei, form("new_name", "LUNCH")},
		{"Channel name can't be empty.", mei, form("new_name", " ")},
		{"Channel 'taken' already exists", mei, form("new_name", "taken")},
		{"Invalid parameters", mei, form("history_public_to_subscribers", "false")},
		{"Invalid parameters", mei, form("is_web_public", "true", "is_private", "true")},
		{"Web-public channels are not enabled.", mei, form("is_web_public", "true")},
		{"A default channel cannot be private.", ada, form("is_private", "true", "is_default_stream", "true")},
		{"You do not have permission to change default channels.", mei, form("is_default_stream", "true")},
		{"Insufficient permission", mei, form("default_push_notifications", "true")},
		{"Insufficient permission", mei, form("can_delete_own_message_group", newValue(members))},
		{"Must be an organization owner", mei, form("message_retention_days", "30")},
		{"Invalid channel folder ID", mei, form("folder_id", "99")},
		{"Channel is not currently deactivated", mei, form("is_archived", "false")},
		{"'old' value does not match the expected value.", mei, form("can_send_message_group", `{"new":`+everybody+`,"old":`+members+`}`)},
		{`can_send_message_group["new"] field is missing`, mei, form("can_send_message_group", `{"old":`+members+`}`)},
		{"'can_subscribe_group' setting cannot be set to 'role:everyone' group.", mei, form("can_subscribe_group", newValue(everybody))},
		{"Unsupported parameter combination: history_public_to_subscribers, can_create_topic_group", mei, form("is_private", "true", "can_create_topic_group", newValue(members))},
	} {
		status := 400
		if strings.HasSuffix(wrong.message, "already exists") {
			status = 409
		}
		equal(t, wrong.form, wrong.c.zulip(status, "PATCH", path, wrong.form+"&description=changed").at("msg"), wrong.message)
	}
	equal(t, "still the same", noam.zulip(200, "GET", path, "").at("stream", "description"), "Where to eat")

	// The usual history of a private channel is protected, and one group without a
	// name stays for each setting that needs one.
	unnamed := s.count("SELECT count(*) FROM groups WHERE name IS NULL")
	mei.zulip(200, "PATCH", path, form("is_private", "true", "can_send_message_group", newValue(onlyPerson(s.mei))))
	mei.zulip(200, "PATCH", path, form("can_send_message_group", newValue(onlyPerson(noamID))))
	equal(t, "groups without a name", s.count("SELECT count(*) FROM groups WHERE name IS NULL"), unnamed+1)
	noam.zulip(400, "GET", path, "")
	equal(t, "history", mei.zulip(200, "GET", path, "").at("stream", "history_public_to_subscribers"), false)
	// Only the group for everyone fits, also when something else changes.
	mei.zulip(400, "PATCH", path, form("can_create_topic_group", newValue(members)))
	mei.zulip(200, "PATCH", path, form("history_public_to_subscribers", "true", "can_create_topic_group", newValue(members)))
	mei.zulip(400, "PATCH", path, form("history_public_to_subscribers", "false"))

	// An administrator changes it, but doesn't get into it that way.
	const closed = "Channel content access is required."
	equal(t, "making it public", ada.zulip(400, "PATCH", path, form("is_private", "false")).at("msg"), closed)
	equal(t, "letting people join", ada.zulip(400, "PATCH", path, form("can_subscribe_group", newValue(admins))).at("msg"), closed)
	equal(t, "letting people add", ada.zulip(400, "PATCH", path, form("can_add_subscribers_group", newValue(admins))).at("msg"), closed)
	// Nor with two changes in one request.
	equal(t, "both", ada.zulip(400, "PATCH", path, form("can_administer_channel_group", newValue(admins), "can_subscribe_group", newValue(admins))).at("msg"), closed)
	ada.zulip(200, "PATCH", path, form("can_administer_channel_group", newValue(admins), "can_subscribe_group", newValue(s.systemGroup("nobody"))))
	equal(t, "still outside", ada.zulip(400, "POST", mySubscriptions, form("subscriptions", named("LUNCH"))).at("msg"), "Unable to access channel (LUNCH).")

	equal(t, "history", s.one(`SELECT count(*)::text FROM audit_entries WHERE object_type = 'channels' AND object_id = $1 AND action = 'changed' AND changes::text LIKE '%can_send_message_group%'`, id), "3")
}

func TestArchiveChannel(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, _ := newPeopleSite(t)
	id := s.newChannel(mei, "Lunch", "subscribers", "["+s.mei+"]")
	path := "/streams/" + id
	ada.zulip(200, "POST", "/default_streams", form("stream_id", id))
	mei.zulip(200, "DELETE", path, "")
	equal(t, "again", mei.zulip(400, "DELETE", path, "").at("msg"), "Channel is already deactivated")
	equal(t, "default", s.one("SELECT is_default::text FROM channels WHERE channel_id = $1", id), "false")
	equal(t, "in my list", fmt.Sprint(mei.zulip(200, "GET", mySubscriptions, "").numbers("subscriptions", "stream_id")), "["+s.one("SELECT channel_id::text FROM channels WHERE name = 'general'")+"]")
	mei.zulip(400, "PATCH", mySubscriptions+"/"+id, form("property", "is_muted", "value", "true"))
	// Its name stays taken, and it can't be a default channel.
	noam.zulip(409, "POST", "/channels/create", form("name", "lunch", "subscribers", "[]"))
	ada.zulip(400, "POST", "/default_streams", form("stream_id", id))
	equal(t, "default while archived", ada.zulip(400, "PATCH", path, form("is_default_stream", "true")).at("msg"), "An archived channel can't be a default channel.")
	mei.zulip(200, "PATCH", path, form("is_archived", "true")) // as in Zulip, that does nothing
	mei.zulip(200, "PATCH", path, form("is_archived", "false", "new_name", "Dinner"))
	equal(t, "still in it", s.isIn(id, s.mei), true)

	// A private channel that everybody left would belong to nobody.
	mei.zulip(200, "PATCH", path, form("is_private", "true"))
	mei.zulip(200, "DELETE", path, "")
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1", id)
	equal(t, "empty", mei.zulip(400, "PATCH", path, form("is_archived", "false")).at("msg"), "Channel is private and have no subscribers")
}

func TestDefaultChannels(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	public, private := s.newChannel(mei, "Public"), s.newChannel(mei, "Private", "invite_only", "true")
	mei.zulip(400, "POST", "/default_streams", form("stream_id", public))
	mei.zulip(400, "DELETE", "/default_streams", form("stream_id", public))
	for range 2 {
		ada.zulip(200, "POST", "/default_streams", form("stream_id", public))
	}
	equal(t, "a private one", ada.zulip(400, "POST", "/default_streams", form("stream_id", private)).at("msg"), "Invalid channel ID")
	s.putIn(private, s.one("SELECT user_id::text FROM users WHERE email = 'ada@example.com'"))
	equal(t, "a private one", ada.zulip(400, "POST", "/default_streams", form("stream_id", private)).at("msg"), "Private channels cannot be made default.")
	s.exec("UPDATE users SET can_create_users = true WHERE email = 'ada@example.com'")
	made := number(ada.zulip(200, "POST", "/users", form("email", "new@example.com", "full_name", "New", "password", "a long password here")).at("user_id"))
	equal(t, "a new account", s.isIn(public, made), true)
	for range 2 {
		ada.zulip(200, "DELETE", "/default_streams", form("stream_id", public))
	}
	made = number(ada.zulip(200, "POST", "/users", form("email", "newer@example.com", "full_name", "Newer", "password", "a long password here")).at("user_id"))
	equal(t, "a later account", s.isIn(public, made), false)
}

func TestOwnChannelSettings(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, _ := newPeopleSite(t)
	id := s.newChannel(ada, "Lunch", "subscribers", "["+s.mei+"]")
	secret := s.newChannel(ada, "Secret", "invite_only", "true")
	const path = mySubscriptions + "/properties"
	changes := func(channel string, pairs ...string) string {
		var all []string
		for i := 0; i < len(pairs); i += 2 {
			all = append(all, `{"stream_id":`+channel+`,"property":"`+pairs[i]+`","value":`+pairs[i+1]+`}`)
		}
		return form("subscription_data", "["+strings.Join(all, ",")+"]")
	}
	before := s.count("SELECT count(*) FROM audit_entries")
	mei.zulip(200, "POST", path, changes(id, "color", `"#123abc"`, "in_home_view", "false", "pin_to_top", "true", "desktop_notifications", "true", "audible_notifications", "false",
		"push_notifications", "true", "email_notifications", "true", "wildcard_mentions_notify", "false"))
	equal(t, "history", s.count("SELECT count(*) FROM audit_entries"), before)
	mine := func(key string) any {
		for i, name := range []string{"Lunch", "general"} {
			r := mei.zulip(200, "GET", mySubscriptions, "")
			if r.at("subscriptions", i, "name") == name && name == "Lunch" {
				return r.at("subscriptions", i, key)
			}
		}
		return nil
	}
	for key, want := range map[string]any{"color": "#123abc", "is_muted": true, "in_home_view": false, "pin_to_top": true, "desktop_notifications": true, "audible_notifications": false, "push_notifications": true,
		"email_notifications": true, "wildcard_mentions_notify": false} {
		equal(t, key, mine(key), want)
	}
	mei.zulip(200, "PATCH", mySubscriptions+"/"+id, form("property", "is_muted", "value", "false"))
	mei.zulip(200, "PATCH", mySubscriptions+"/"+id, form("property", "color", "value", "#ffffff"))
	equal(t, "muted", mine("is_muted"), false)
	for wrong, message := range map[string]string{
		changes(id, "color", `"#000000"`, "is_muted", `"yes"`): "is_muted is not a boolean",
		changes(id, "color", "true"):                           "color is not a valid hex color code",
		changes(id, "color", `"red"`):                          "color is not a valid hex color code",
		changes(id, "active", "true"):                          "Unknown subscription property: active",
		changes(id, "is_muted", "null"):                        "is_muted is not a boolean",
		changes(secret, "is_muted", "true"):                    "Invalid channel ID",
		`subscription_data=[{"stream_id":` + id + `}]`:         `subscription_data[0]["property"] field is missing: Field required`,
	} {
		equal(t, wrong, mei.zulip(400, "POST", path, wrong).at("msg"), message)
	}
	equal(t, "color", mine("color"), "#ffffff")
	equal(t, "not in it", noam.zulip(400, "PATCH", mySubscriptions+"/"+id, form("property", "is_muted", "value", "true")).at("msg"), "Not subscribed to channel ID "+id)
	// Someone who left learns nothing, and changes nothing.
	s.putIn(secret, s.mei)
	mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Secret")))
	equal(t, "left", mei.zulip(400, "PATCH", mySubscriptions+"/"+secret, form("property", "is_muted", "value", "true")).at("msg"), "Invalid channel ID")
}

// Two requests of one person that change the same channels in another order.
func TestTwoOwnChanges(t *testing.T) {
	t.Parallel()
	s, _, mei, _, _ := newPeopleSite(t)
	var there, back []string
	for i := range 20 {
		id := s.newChannel(mei, fmt.Sprint("Channel ", i), "subscribers", "["+s.mei+"]")
		one := `{"stream_id":` + id + `,"property":"is_muted","value":true}`
		there, back = append(there, one), append([]string{one}, back...)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		list := there
		if i%2 == 1 {
			list = back
		}
		wg.Go(func() {
			status, err := mei.send("POST", "/json"+mySubscriptions+"/properties", form("subscription_data", "["+strings.Join(list, ",")+"]"))
			if err != nil || status != 200 {
				t.Error(status, err)
			}
		})
	}
	wg.Wait()
}

func TestChannelFolders(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	mei.zulip(400, "POST", "/channel_folders/create", form("name", "Mine"))
	add := func(name string) string {
		return number(ada.zulip(200, "POST", "/channel_folders/create", form("name", name, "description", "<b>")).at("channel_folder_id"))
	}
	one, two := add("One"), add("Two")
	list := func(query string) string {
		return strings.Join(mei.zulip(200, "GET", "/channel_folders"+query, "").numbers("channel_folders", "id"), " ")
	}
	equal(t, "order", list(""), one+" "+two)
	ada.zulip(200, "PATCH", "/channel_folders", form("order", "["+two+","+one+"]"))
	equal(t, "new order", list(""), two+" "+one)
	three := add("Three")
	equal(t, "a new one is the last", list(""), two+" "+one+" "+three)
	equal(t, "incomplete", ada.zulip(400, "PATCH", "/channel_folders", form("order", "["+two+"]")).at("msg"), "Invalid order mapping.")
	mei.zulip(400, "PATCH", "/channel_folders", form("order", "["+one+","+two+","+three+"]"))
	equal(t, "rendered", mei.zulip(200, "GET", "/channel_folders", "").at("channel_folders", 0, "rendered_description"), "<p>&lt;b&gt;</p>")

	path := "/channel_folders/"
	equal(t, "taken", ada.zulip(400, "PATCH", path+one, form("name", "TWO", "description", "x")).at("msg"), "Channel folder name already in use")
	equal(t, "empty", ada.zulip(400, "PATCH", path+one, form("name", " ")).at("msg"), "Channel folder name can't be empty.")
	equal(t, "missing", ada.zulip(400, "PATCH", path+"999", form("name", "x")).at("msg"), "Invalid channel folder ID")
	mei.zulip(400, "PATCH", path+one, form("name", "Hers"))
	ada.zulip(200, "PATCH", path+one, form("name", "ONE"))
	channel := s.newChannel(ada, "Lunch", "folder_id", one)
	equal(t, "in use", ada.zulip(400, "PATCH", path+one, form("is_archived", "true")).at("msg"), "You need to remove all the channels from this folder to archive it.")
	ada.zulip(200, "PATCH", "/streams/"+channel, form("description", "stays in it"))
	equal(t, "folder", number(mei.zulip(200, "GET", "/streams/"+channel, "").at("stream", "folder_id")), one)
	ada.zulip(200, "PATCH", "/streams/"+channel, form("folder_id", "null"))
	equal(t, "no folder", mei.zulip(200, "GET", "/streams/"+channel, "").at("stream", "folder_id"), nil)
	ada.zulip(200, "PATCH", path+one, form("is_archived", "true"))
	equal(t, "without archived ones", list(""), two+" "+three)
	equal(t, "with them", list("?include_archived=true"), two+" "+one+" "+three)
	// Its name is free now, and it can't come back beside another with it.
	add("one")
	equal(t, "back", ada.zulip(400, "PATCH", path+one, form("is_archived", "false")).at("msg"), "Channel folder name already in use")
	ada.zulip(200, "PATCH", path+one, form("is_archived", "false", "name", "First"))
	equal(t, "history", s.one("SELECT string_agg(action, ' ' ORDER BY id) FROM audit_entries WHERE object_type = 'channel_folders' AND object_id = $1", one), "created changed disabled enabled")
}

// Invitations with channels: checked when made and when accepted.
func TestInviteToChannels(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	withMail(s)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	public := s.newChannel(ada, "Public")
	secret := s.newChannel(ada, "Secret", "invite_only", "true")
	hers := s.newChannel(mei, "Hers", "invite_only", "true", "subscribers", "["+s.mei+"]")
	general := s.one("SELECT channel_id::text FROM channels WHERE name = 'general'")
	invite := func(c *client, status int, email string, more ...string) reply {
		t.Helper()
		return c.zulip(status, "POST", invites, form(append([]string{"invitee_emails", email}, more...)...))
	}
	accept := func(c *client, email string, status int) {
		t.Helper()
		s.anonymous().want(status, "POST", "/whisperwell/1/join", joining(c.copyLink(s.invitation(email)), "New"))
	}
	in := func(email string) string {
		return s.one(`SELECT coalesce(string_agg(name, ' ' ORDER BY name COLLATE "C"), '') FROM subscriptions JOIN channels USING (channel_id) JOIN users USING (user_id) WHERE email = $1`, email)
	}

	for _, c := range []*client{ada, mei} { // not even an owner who isn't in it
		channel := secret
		if c == ada {
			channel = hers
		}
		equal(t, "a private channel", invite(c, 400, "a@example.org", "stream_ids", "["+channel+"]").at("msg"), "Invalid channel ID "+channel+". No invites were sent.")
	}
	invite(mei, 200, "guest@example.org", "stream_ids", "["+hers+","+hers+"]", "invite_as", "600")
	invite(mei, 200, "both@example.org", "stream_ids", "["+public+","+general+"]", "include_realm_default_subscriptions", "true")
	invite(mei, 200, "none@example.org", "stream_ids", "[]")
	// Ada may not get the link of an invitation to a channel that she can't open.
	ada.want(409, "POST", "/whisperwell/1/invitation/"+s.invitation("guest@example.org")+"/link", "")
	s.putIn(hers, s.one("SELECT user_id::text FROM users WHERE email = 'ada@example.com'"))
	for _, email := range []string{"guest", "both", "none"} {
		accept(ada, email+"@example.org", 204)
	}
	equal(t, "only that channel", in("guest@example.org"), "Hers")
	equal(t, "both", in("both@example.org"), "Public general")
	equal(t, "none", in("none@example.org"), "")

	invite(mei, 200, "kim@example.org", "stream_ids", "["+hers+"]")
	token := ada.copyLink(s.invitation("kim@example.org"))
	// Whoever invited left the channel, so they can't give it any more.
	mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Hers")))
	s.anonymous().want(400, "POST", "/whisperwell/1/join", joining(token, "Kim"))
	s.putIn(hers, s.mei)
	// An archived channel is left out.
	mei.zulip(200, "DELETE", "/streams/"+hers, "")
	s.anonymous().want(204, "POST", "/whisperwell/1/join", joining(token, "Kim"))
	equal(t, "without the archived one", in("kim@example.org"), "")

	// The same for a link for several people.
	s.putIn(secret, s.one("SELECT user_id::text FROM users WHERE email = 'ada@example.com'"))
	admin := s.addUser("ines@example.com", "Ines", auth.Administrator)
	ines := s.signIn("ines@example.com")
	ines.zulip(400, "POST", "/invites/multiuse", form("stream_ids", "["+secret+"]"))
	ada.zulip(200, "POST", "/invites/multiuse", form("stream_ids", "["+secret+"]"))
	equal(t, "the link for its maker", strings.Contains(fmt.Sprint(ada.zulip(200, "GET", "/invites", "").at("invites")), "link_url"), true)
	equal(t, "the link for another", strings.Contains(fmt.Sprint(ines.zulip(200, "GET", "/invites", "").at("invites")), "link_url"), false)
	// Not by archiving the channel for a moment, either.
	ines.zulip(200, "DELETE", "/streams/"+secret, "")
	equal(t, "the link while it's archived", strings.Contains(fmt.Sprint(ines.zulip(200, "GET", "/invites", "").at("invites")), "link_url"), false)
	ines.want(409, "POST", "/whisperwell/1/invitation/"+s.one("SELECT max(invitation_id)::text FROM invitations")+"/link", "")
	ines.zulip(200, "PATCH", "/streams/"+secret, form("is_archived", "false"))
	s.putIn(secret, admin)
	equal(t, "for someone in it", strings.Contains(fmt.Sprint(ines.zulip(200, "GET", "/invites", "").at("invites")), "link_url"), true)
}
