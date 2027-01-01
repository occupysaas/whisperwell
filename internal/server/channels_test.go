package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

const mySubscriptions = "/users/me/subscriptions"

// newChannel makes a channel without anybody in it. more is added to the form.
func (s *site) newChannel(c *client, name string, more ...string) string {
	s.t.Helper()
	return number(c.zulip(200, "POST", "/channels/create", form(append([]string{"name", name, "subscribers", "[]"}, more...)...)).at("id"))
}

func (s *site) putIn(channel string, people ...string) {
	s.t.Helper()
	for _, id := range people {
		s.exec("SELECT join_channels(ARRAY[$1::bigint], ARRAY[$2::bigint], NULL)", id, channel)
	}
}

func (s *site) isIn(channel, person string) bool {
	s.t.Helper()
	return s.one("SELECT EXISTS (SELECT FROM subscriptions WHERE channel_id = $1 AND user_id = $2 AND active)::text", channel, person) == "true"
}

// numbers are the values of a key in a list, or the list itself.
func (r reply) numbers(list, key string) (out []string) {
	r.t.Helper()
	for _, one := range r.at(list).([]any) {
		if key != "" {
			one = one.(map[string]any)[key]
		}
		out = append(out, number(one))
	}
	return out
}

func quoted(names ...string) string {
	data, _ := json.Marshal(names)
	return string(data)
}

func named(name string) string { return `[{"name":` + strings.Trim(quoted(name), "[]") + `}]` }

// Every kind of person against every kind of channel, for each operation that
// shows a channel or lets someone in.
func TestWhoSeesAChannel(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	const nothing, know, open = 0, 1, 2
	add := func(name string, role auth.Role) (string, *client) {
		id := s.addUser(name+"@example.com", name, role)
		return id, s.signIn(name + "@example.com")
	}
	ownerID, owner := add("owner", auth.Owner)
	adminID, admin := add("admin", auth.Administrator)
	moderatorID, moderator := add("moderator", auth.Moderator)
	memberID, member := add("member", auth.Member)
	guestID, guest := add("guest", auth.Guest)
	insideID, inside := add("inside", auth.Member)
	guestInsideID, guestInside := add("guestinside", auth.Guest)
	leftID, left := add("left", auth.Member)
	adderID, adder := add("adder", auth.Member)
	joinerID, joiner := add("joiner", auth.Member)
	managerID, manager := add("manager", auth.Member)
	guestAdderID, guestAdder := add("guestadder", auth.Guest)
	// The right comes through a group inside a group.
	group := s.newGroup(ada, "Adders", "members=["+adderID+","+guestAdderID+"]")
	outer := s.newGroup(ada, "Outer", "subgroups=["+group+"]")
	only := func(id string) string { return `{"direct_members":[` + id + `],"direct_subgroups":[]}` }
	rights := []string{"can_add_subscribers_group", outer, "can_subscribe_group", only(joinerID), "can_administer_channel_group", only(managerID)}
	s.exec("UPDATE channels SET is_default = false")
	public := s.newChannel(ada, "Public", rights...)
	private := s.newChannel(ada, "Private", append(rights, "invite_only", "true")...)
	archived := s.newChannel(ada, "Archived", append(rights, "invite_only", "true")...)
	for _, channel := range []string{public, private, archived} {
		s.putIn(channel, insideID, guestInsideID, leftID)
		s.exec("UPDATE subscriptions SET active = false WHERE user_id = $1", leftID)
	}
	s.exec("UPDATE channels SET archived = true WHERE channel_id = $1", archived)

	for _, who := range []struct {
		name            string
		id              string
		c               *client
		public, private int
	}{
		{"owner", ownerID, owner, open, know},
		{"administrator", adminID, admin, open, know},
		{"moderator", moderatorID, moderator, open, nothing},
		{"member", memberID, member, open, nothing},
		{"guest", guestID, guest, nothing, nothing},
		{"inside", insideID, inside, open, open},
		{"guest inside", guestInsideID, guestInside, open, open},
		{"left", leftID, left, open, nothing},
		{"may add", adderID, adder, open, open},
		{"may join", joinerID, joiner, open, open},
		{"administers", managerID, manager, open, know},
		{"guest who may add", guestAdderID, guestAdder, nothing, nothing},
	} {
		for _, channel := range []struct {
			name, id string
			want     int
			archived bool
		}{{"Public", public, who.public, false}, {"Private", private, who.private, false}, {"Archived", archived, who.private, true}} {
			check := func(what string, may bool, got bool) {
				t.Helper()
				if got != may {
					t.Errorf("%s, %s: %s = %v, want %v", who.name, channel.name, what, got, may)
				}
			}
			status := func(may bool, method, path, form string) reply {
				if may {
					return who.c.zulip(200, method, path, form)
				}
				return who.c.zulip(400, method, path, form)
			}
			knows, opens := channel.want >= know, channel.want >= open
			r := status(knows, "GET", "/streams/"+channel.id, "")
			if !knows {
				equal(t, "the answer", r.at("msg"), "Invalid channel ID")
			}
			status(knows, "GET", "/streams/"+channel.id+"/members", "")
			status(knows && !channel.archived, "GET", "/users/"+insideID+"/subscriptions/"+channel.id, "")
			status(opens && !channel.archived, "GET", "/get_stream_id?stream="+channel.name, "")
			in := func(query string) bool {
				return slices.Contains(who.c.zulip(200, "GET", "/streams?exclude_archived=false&"+query, "").numbers("streams", "stream_id"), channel.id)
			}
			check("in the list of all", knows, in("include_all=true"))
			check("in the list of those to open", opens, in("include_can_access_content=true"))
			check("in the usual list", s.isIn(channel.id, who.id) || opens && channel.name == "Public", in(""))
			check("in the list of one's own", s.isIn(channel.id, who.id), in("include_public=false"))
			check("in someone's channels", knows, slices.Contains(who.c.zulip(200, "GET", "/users/"+insideID+"/channels", "").numbers("subscribed_channel_ids", ""), channel.id))
			check("in the subscriptions", s.isIn(channel.id, who.id) && !channel.archived,
				slices.Contains(who.c.zulip(200, "GET", mySubscriptions, "").numbers("subscriptions", "stream_id"), channel.id))
		}
	}

	// Joining comes last, because it changes who knows of a channel.
	for _, who := range []struct {
		id  string
		c   *client
		may bool
	}{{adminID, admin, false}, {memberID, member, false}, {guestID, guest, false}, {guestAdderID, guestAdder, false}, {leftID, left, false}, {managerID, manager, false}, {joinerID, joiner, true}, {adderID, adder, true}} {
		status := 400
		if who.may {
			status = 200
		}
		who.c.zulip(status, "POST", mySubscriptions, form("subscriptions", named("Private")))
		equal(t, "in the private channel: "+who.id, s.isIn(private, who.id), who.may)
	}
	guest.zulip(400, "POST", mySubscriptions, form("subscriptions", named("Public")))
}

func TestMakeChannel(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	r := mei.zulip(200, "POST", "/channels/create", form("name", "  Lunch ", "subscribers", "["+s.mei+","+noamID+"]", "description", "Where\nto <eat>", "announce", "true"))
	equal(t, "ignored", fmt.Sprint(r.at("ignored_parameters_unsupported")), "[announce]")
	one := noam.zulip(200, "GET", "/streams/"+number(r.at("id")), "")
	equal(t, "name", one.at("stream", "name"), "Lunch")
	equal(t, "description", one.at("stream", "description"), "Where to <eat>")
	equal(t, "rendered", one.at("stream", "rendered_description"), "<p>Where to &lt;eat&gt;</p>")
	equal(t, "people", number(one.at("stream", "subscriber_count")), "2")
	equal(t, "administers", fmt.Sprint(one.at("stream", "can_administer_channel_group", "direct_members")), "["+s.mei+"]")
	equal(t, "taken", mei.zulip(409, "POST", "/channels/create", form("name", "LUNCH", "subscribers", "[]")).at("code"), "CHANNEL_ALREADY_EXISTS")

	guests := `{"direct_members":[` + noamID + `],"direct_subgroups":[]}`
	for _, wrong := range []struct{ message, more string }{
		{"Channel name too long (limit: 60 characters).", form("name", strings.Repeat("é", 61))},
		{"name cannot be blank", form("name", "  ")},
		{"Invalid character in channel name, at position 2.", form("name", "a\x00b")},
		{"Insufficient permission", form("name", "a", "is_default_stream", "true")},
		{"Insufficient permission", form("name", "a", "default_push_notifications", "true")},
		{"Insufficient permission", form("name", "a", "can_delete_any_message_group", guests)},
		{"Web-public channels are not enabled.", form("name", "a", "is_web_public", "true")},
		{"Must be an organization owner", form("name", "a", "message_retention_days", "30")},
		{"Bad value for 'message_retention_days': 0", form("name", "a", "message_retention_days", "0")},
		{"Invalid channel folder ID", form("name", "a", "folder_id", "99")},
		{"'can_subscribe_group' setting cannot be set to 'role:everyone' group.", form("name", "a", "can_subscribe_group", s.systemGroup("everyone"))},
		{"Unsupported parameter combination: history_public_to_subscribers, can_create_topic_group", form("name", "a", "invite_only", "true", "can_create_topic_group", s.systemGroup("members"))},
		{"No such user", form("name", "a", "subscribers", "[999999]")},
	} {
		more := wrong.more
		if !strings.Contains(more, "subscribers") {
			more += "&subscribers=[]"
		}
		equal(t, more, mei.zulip(400, "POST", "/channels/create", more).at("msg"), wrong.message)
	}
	equal(t, "nothing was saved", s.count("SELECT count(*) FROM channels WHERE name = 'a'"), 0)
	equal(t, "nor a group without a use", s.count(`SELECT count(*) FROM groups WHERE name IS NULL`), 1)
	ada.zulip(400, "POST", "/channels/create", form("name", "a", "subscribers", "[]", "is_default_stream", "true", "invite_only", "true"))
	ada.zulip(200, "POST", "/channels/create", form("name", "a", "subscribers", "[]", "message_retention_days", `"realm_default"`, "can_send_message_group", s.systemGroup("administrators"), "invite_only", "true"))
	shown := ada.zulip(200, "GET", "/streams?include_all=true&include_default=true", "")
	equal(t, "announcements", shown.at("streams", 1, "is_announcement_only"), true)
	equal(t, "history", shown.at("streams", 1, "history_public_to_subscribers"), false)
	equal(t, "default", fmt.Sprint(shown.at("streams", 1, "is_default"), shown.at("streams", 2, "is_default")), "false true")
}

// Someone who can't make channels gets the same answer for a hidden channel as for none.
func TestHiddenNamesAnswerAlike(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, _ := newPeopleSite(t)
	s.addUser("guest@example.com", "Guest", auth.Guest)
	s.newChannel(ada, "Secret", "invite_only", "true")
	s.exec("UPDATE permissions SET can_create_public_channel_group = system_group('role:administrators'), can_create_private_channel_group = system_group('role:administrators')")
	for who, c := range map[string]*client{"member": noam, "guest": s.signIn("guest@example.com")} {
		for _, method := range []string{"POST", "DELETE"} {
			answer := func(name string) string {
				list := named(name)
				if method == "DELETE" {
					list = quoted(name)
				}
				return strings.ReplaceAll(fmt.Sprint(c.zulip(400, method, mySubscriptions, form("subscriptions", list)).body), name, "NAME")
			}
			equal(t, who+" "+method, answer("Secret"), answer("Nowhere"))
		}
	}
}

func TestJoinAndLeave(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	// It makes a channel that doesn't exist.
	r := mei.zulip(200, "POST", mySubscriptions, form("subscriptions", `[{"name":"Lunch","color":"#123456","description":"Food"},{"name":"lunch"},{"name":"general"}]`))
	equal(t, "joined", fmt.Sprint(r.at("subscribed", s.mei)), "[Lunch]")
	equal(t, "already", fmt.Sprint(r.at("already_subscribed", s.mei)), "[general]")
	equal(t, "messages", r.at("new_subscription_messages_sent"), true)
	mine := mei.zulip(200, "GET", mySubscriptions+"?include_subscribers=true", "")
	equal(t, "color", mine.at("subscriptions", 0, "color"), "#123456")
	equal(t, "in home view", mine.at("subscriptions", 0, "in_home_view"), true)
	equal(t, "people", strings.Join(func() []string {
		var ids []string
		for _, id := range mine.at("subscriptions", 0, "subscribers").([]any) {
			ids = append(ids, number(id))
		}
		return ids
	}(), ","), s.mei)

	// Members add others to a channel that they can open, by number or address.
	noam.zulip(200, "POST", mySubscriptions, form("subscriptions", named("Lunch"), "principals", "["+guestID+"]"))
	ada.zulip(200, "POST", mySubscriptions, form("subscriptions", named("Lunch"), "principals", `["noam@example.com"]`))
	// Noam doesn't see Mei's address, and can't find out whose it is.
	equal(t, "a hidden address", noam.zulip(400, "POST", mySubscriptions, form("subscriptions", named("Lunch"), "principals", `["mei@example.com"]`)).at("msg"), "No such user")

	// Coming back keeps the color.
	mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Lunch")))
	equal(t, "left", s.isIn(s.one("SELECT channel_id::text FROM channels WHERE name = 'Lunch'"), s.mei), false)
	mei.zulip(200, "POST", mySubscriptions, form("subscriptions", `[{"name":"Lunch","color":"#ffffff"}]`))
	equal(t, "color", mei.zulip(200, "GET", mySubscriptions, "").at("subscriptions", 0, "color"), "#123456")

	// A color that someone chose isn't given again, whatever its capitals.
	noam.zulip(200, "POST", mySubscriptions, form("subscriptions", `[{"name":"One","color":"#A6C7E5"},{"name":"Two"},{"name":"Three"}]`))
	equal(t, "colors", s.one("SELECT string_agg(color, ' ' ORDER BY channel_id) FROM subscriptions JOIN channels USING (channel_id) WHERE user_id = $1 AND name IN ('One', 'Two', 'Three')", noamID), "#A6C7E5 #e79ab5 #bfd56f")

	// Taking others out: not another member or a guest, but whoever administers it.
	equal(t, "another member", noam.zulip(400, "DELETE", mySubscriptions, form("subscriptions", quoted("Lunch"), "principals", "["+guestID+"]")).at("msg"), "Insufficient permission")
	guest.zulip(400, "DELETE", mySubscriptions, form("subscriptions", quoted("Lunch"), "principals", "["+noamID+"]"))
	r = mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Lunch"), "principals", "["+guestID+"]"))
	equal(t, "removed", fmt.Sprint(r.at("removed"), r.at("not_removed")), "[Lunch] []")
	r = ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Lunch"), "principals", "["+guestID+"]"))
	equal(t, "removed again", fmt.Sprint(r.at("removed"), r.at("not_removed")), "[] [Lunch]")
	guest.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("general")))
	equal(t, "missing", mei.zulip(400, "DELETE", mySubscriptions, form("subscriptions", quoted("Nowhere"))).at("msg"), "Channel(s) (Nowhere) do not exist")

	// Who may take others out still has to know of the channel.
	s.newChannel(ada, "Secret", "invite_only", "true", "can_remove_subscribers_group", s.systemGroup("everyone"))
	s.putIn(s.one("SELECT channel_id::text FROM channels WHERE name = 'Secret'"), s.mei)
	noam.zulip(400, "DELETE", mySubscriptions, form("subscriptions", quoted("Secret"), "principals", "["+s.mei+"]"))
	for _, c := range []*client{noam, guest} {
		for _, name := range []string{"secret", "Nowhere"} {
			equal(t, "a name to guess for someone else", c.zulip(400, "DELETE", mySubscriptions, form("subscriptions", quoted(name), "principals", "["+s.mei+"]")).at("msg"), "Channel(s) ("+name+") do not exist")
		}
		equal(t, "a name to guess", c.zulip(400, "DELETE", mySubscriptions, form("subscriptions", `["secret","Nowhere"]`)).at("msg"), "Channel(s) (secret, Nowhere) do not exist")
	}
	r = noam.zulip(400, "POST", mySubscriptions, form("subscriptions", `[{"name":"Secret"},{"name":"New"}]`))
	equal(t, "a private channel", r.at("msg"), "Unable to access channel (Secret).")
	equal(t, "nothing was made", s.count("SELECT count(*) FROM channels WHERE name = 'New'"), 0)
	r = noam.zulip(200, "POST", mySubscriptions, form("subscriptions", `[{"name":"Secret"},{"name":"New"}]`, "authorization_errors_fatal", "false"))
	equal(t, "left out", fmt.Sprint(r.at("unauthorized"), r.at("subscribed", noamID)), "[Secret] [New]")
	mei.zulip(400, "POST", mySubscriptions, form("subscriptions", `[{"name":"x","color":"red"}]`))

	// Someone who is deactivated isn't listed, and is still in it when they come back.
	s.deactivate(noamID)
	lunch := s.one("SELECT channel_id::text FROM channels WHERE name = 'Lunch'")
	equal(t, "people", strings.Join(ada.zulip(200, "GET", "/streams/"+lunch+"/members", "").numbers("subscribers", ""), ","), s.mei)
	equal(t, "someone deactivated", ada.zulip(400, "GET", "/users/"+noamID+"/channels", "").at("msg"), "User is deactivated")
	ada.zulip(200, "POST", "/users/"+noamID+"/reactivate", "")
	equal(t, "still in it", s.isIn(lunch, noamID), true)

	// The history says who did it, and nobody for an account made at the server.
	equal(t, "history", s.one(`SELECT string_agg(actor_name || ' ' || action || ' ' || object_name, ', ' ORDER BY id) FROM audit_entries
		WHERE object_type = 'subscriptions' AND changes @> jsonb_build_array(jsonb_build_object('changedTo', $1::text)) OR object_type = 'subscriptions' AND changes @> jsonb_build_array(jsonb_build_object('changedFrom', $1::text))`, guestID),
		" added general, Noam Levy added Lunch, Mei Tanaka removed Lunch, Guest removed general")
}

// Two people who make a channel with one name at once: one makes it, and the
// other's people aren't let into it.
func TestTwoMakeOneChannel(t *testing.T) {
	t.Parallel()
	s, _, mei, noam, noamID := newPeopleSite(t)
	for i := range 5 {
		name := fmt.Sprint("Race ", i)
		var wg sync.WaitGroup
		for _, c := range []*client{mei, noam} {
			wg.Go(func() {
				if _, err := c.send("POST", "/json"+mySubscriptions, form("subscriptions", named(name), "invite_only", "true")); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		equal(t, "people", s.one(`SELECT count(*)::text FROM subscriptions JOIN channels USING (channel_id) WHERE name = $1 AND user_id IN ($2, $3)`, name, s.mei, noamID), "1")
		equal(t, "only the maker", s.one(`SELECT (creator_id = user_id)::text FROM subscriptions JOIN channels USING (channel_id) WHERE name = $1`, name), "true")
	}
}

// Every way to get an account starts in the default channels.
func TestNewAccountsStartInGeneral(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	s.exec("UPDATE users SET can_create_users = true WHERE email = 'ada@example.com'")
	ada.zulip(200, "POST", "/users", form("email", "new@example.com", "full_name", "New", "password", "a long password here"))
	equal(t, "without general", s.count(`SELECT count(*) FROM users u WHERE server_bot IS NULL AND NOT EXISTS (SELECT FROM subscriptions s JOIN channels c USING (channel_id) WHERE s.user_id = u.user_id AND c.name = 'general')`), 0)
}

// A group that says who may do something in a channel stays.
func TestGroupUsedByAChannel(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	group := s.newGroup(ada, "Writers")
	channel := s.newChannel(ada, "News", "can_send_message_group", `{"direct_members":[],"direct_subgroups":[`+group+`]}`)
	r := ada.zulip(400, "POST", userGroups+"/"+group+"/deactivate", "")
	equal(t, "code", r.at("code"), "CANNOT_DEACTIVATE_GROUP_IN_USE")
	equal(t, "channel", number(r.at("objections", 0, "channel_id")), channel)
	s.exec("UPDATE channels SET archived = true WHERE channel_id = $1", channel)
	ada.zulip(200, "POST", userGroups+"/"+group+"/deactivate", "")

	// The refusal doesn't tell about a private channel, but it stays one.
	mine := s.newGroup(mei, "Mine")
	s.newChannel(ada, "Secret", "invite_only", "true", "can_send_message_group", mine)
	r = mei.zulip(400, "POST", userGroups+"/"+mine+"/deactivate", "")
	equal(t, "code", r.at("code"), "CANNOT_DEACTIVATE_GROUP_IN_USE")
	equal(t, "objections", fmt.Sprint(r.at("objections")), "[]")
	equal(t, "objections for an administrator", fmt.Sprint(len(ada.zulip(400, "POST", userGroups+"/"+mine+"/deactivate", "").at("objections").([]any))), "1")
}
