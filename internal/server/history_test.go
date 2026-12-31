package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestHistory(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	inesID := s.addUser("ines@example.com", "Ines Duarte", auth.Administrator)
	ines := s.signIn("ines@example.com")
	const secretText = "the surprise party is on friday"
	tea := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(tea, s.ada, s.mei)
	said := mei.say(tea, "Plan", secretText)
	ada.zulip(200, "PATCH", "/streams/"+tea, form("can_send_message_group", newValue(`{"direct_members":[`+noamID+`],"direct_subgroups":[`+s.systemGroup("moderators")+`]}`)))
	ada.zulip(200, "DELETE", "/messages/"+said, "")
	ada.zulip(200, "PATCH", "/users/"+noamID, form("role", "300"))
	ines.zulip(200, "PATCH", "/users/"+noamID, form("full_name", "Noam L."))
	s.exec("UPDATE users SET can_change_emails = true WHERE user_id = $1", s.ada)
	ada.zulip(200, "PATCH", "/users/"+noamID, form("new_email", "secret-address@example.com"))
	ada.zulip(200, "PATCH", "/realm", form("message_content_edit_limit_seconds", "3600"))

	mei.want(403, "GET", "/whisperwell/1/history", "")
	for _, wrong := range []string{"kind=everything", "before=x", "person=0"} {
		ada.want(400, "GET", "/whisperwell/1/history?"+wrong, "")
	}
	type value struct {
		Text                     *string
		People, Groups, Channels []string
	}
	type entry struct {
		ID                                        int64
		ActorID                                   *int64
		ActorName, Kind, Type, Action, ObjectName string
		Changes                                   []struct {
			Field    string
			From, To *value
		}
	}
	read := func(c *client, query string) (list []entry, more bool, raw string) {
		t.Helper()
		data, err := json.Marshal(c.want(200, "GET", "/whisperwell/1/history?"+query, "").body)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Entries []entry
			More    bool
		}
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatal(err)
		}
		return page.Entries, page.More, string(data)
	}
	all, more, raw := read(ines, "")
	equal(t, "all of it", more, false)
	for _, secret := range []string{secretText, "surprise", "example.com", "Plan"} {
		equal(t, "says "+secret, strings.Contains(raw, secret), false)
	}
	short := func(list []entry) string {
		out := []string{}
		for _, one := range list {
			text := fmt.Sprintf("%s %s %s %s", one.ActorName, one.Action, one.Type, one.ObjectName)
			for _, c := range one.Changes {
				show := func(v *value) string {
					if v == nil {
						return "-"
					}
					if v.Text != nil {
						return *v.Text
					}
					return fmt.Sprint(v.People, v.Groups, v.Channels)
				}
				text += fmt.Sprintf(", %s: %s > %s", c.Field, show(c.From), show(c.To))
			}
			out = append(out, text)
		}
		return strings.Join(out, "\n")
	}
	equal(t, "the newest", short(all[:6]), strings.Join([]string{
		"Ada Bello changed message_settings , message_content_edit_limit_seconds: 600 > 3600",
		"Ada Bello changed users Noam L., email: - > -",
		"Ines Duarte changed users Noam L., name: Noam Levy > Noam L.",
		"Ada Bello promoted users Noam Levy, role: 400 > 300",
		"Ada Bello deleted messages , channel_id: [] [] [Tea] > -, sender_id: [Mei Tanaka] [] [] > -",
		"Ada Bello changed channels Tea, can_send_message_group: [] [role:everyone] [] > [Noam L.] [role:moderators] []",
	}, "\n"))
	one, _, _ := read(ada, "person="+inesID)
	equal(t, "of one person", short(one), short(all[2:3]))
	kinds, _, _ := read(ada, "kind=messages")
	equal(t, "of one kind", short(kinds), short(all[0:1])+"\n"+short(all[4:5]))
	older, _, _ := read(ada, fmt.Sprintf("before=%d", all[5].ID))
	equal(t, "older ones", short(older), short(all[6:]))

	s.exec("INSERT INTO audit_entries (actor, actor_name, origin, category, action, object_type, object_id, object_name, changes) SELECT '', '', 'x', 'x', 'changed', 'later', '1', 'n' || n, '[]' FROM generate_series(1, 60) n")
	many, more, _ := read(ada, "")
	equal(t, "a page", fmt.Sprint(len(many), more, many[0].ActorID == nil, many[0].Kind, many[0].ObjectName), "50 true trueothern60")
	rest, _, _ := read(ada, fmt.Sprintf("before=%d", many[49].ID))
	equal(t, "the next page", len(rest), 10+len(all))

	// Names with an address in them aren't kept, also if they get one later.
	s.exec("UPDATE channels SET name = 'tea@example.com' WHERE channel_id = $1", tea)
	ada.want(204, "PUT", "/whisperwell/1/presence", `{"disabled":true}`)
	s.exec("INSERT INTO audit_entries (actor, actor_name, origin, category, action, object_type, object_id, object_name, changes) VALUES ('', '', 'api', 'signIn', 'limited', 'users', '1', 'Mei', '[]')")
	s.exec(`INSERT INTO audit_entries (actor, actor_name, origin, category, action, object_type, object_id, object_name, changes)
		VALUES ('', '', 'api', 'people', 'changed', 'user_settings', $1::bigint::text, '', '[{"fieldName":"color_scheme","changedFrom":"1","changedTo":"2"}]')`, s.mei)
	late, _, raw := read(ada, "kind=messages")
	equal(t, "the channel now", strings.Contains(raw, "tea@"), false)
	equal(t, "its number", (*late[1].Changes[0].From).Channels[0], tea)
	signIn, _, _ := read(ada, "kind=signIn")
	equal(t, "too many attempts", short(signIn), " limited users Mei")
	settings, _, _ := read(ada, "kind=people")
	equal(t, "someone's settings", short(settings[:1]), " changed user_settings Mei Tanaka, color_scheme: 1 > 2")
}
