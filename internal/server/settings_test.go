package server

import (
	"fmt"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestPersonalSettings(t *testing.T) {
	s, ada, mei, _, _ := newPeopleSite(t)
	defaults := "/realm/user_settings_defaults"
	mei.zulip(400, "PATCH", defaults, form("color_scheme", "2"))
	ada.zulip(200, "PATCH", defaults, form("color_scheme", "2", "email_address_visibility", "4"))
	id := s.addBare("new@example.com", "New Person", auth.Member)
	equal(t, "defaults", s.one("SELECT settings->>'color_scheme'||':'||email_visibility FROM users WHERE user_id=$1", id), "2:4")
	state := func() object {
		return mei.zulip(200, "POST", "/register", form("fetch_event_types", `["user_settings"]`)).at("user_settings").(object)
	}
	mei.zulip(400, "PATCH", "/settings", form("color_scheme", "3", "notification_sound", "bogus"))
	equal(t, "unchanged", state()["color_scheme"], float64(1))
	var wg sync.WaitGroup
	for k, v := range map[string]string{"color_scheme": "2", "enter_sends": "false"} {
		wg.Go(func() {
			if status, err := mei.send("PATCH", "/json/settings", form(k, v)); err != nil || status != 200 {
				t.Errorf("%s: status %d, %v", k, status, err)
			}
		})
	}
	wg.Wait()
	target := `{"user_ids":[` + s.mei + `],"skip_if_already_edited":true}`
	mei.zulip(400, "PATCH", "/settings", form("target_users", target, "color_scheme", "1"))
	ada.zulip(400, "PATCH", "/settings", form("target_users", target, "presence_enabled", "false"))
	ada.zulip(200, "PATCH", "/settings", form("target_users", target, "color_scheme", "3", "fluid_layout_width", "true"))
	got := state()
	equal(t, "edited", got["color_scheme"], float64(2))
	equal(t, "also edited", got["enter_sends"], false)
	equal(t, "admin", got["fluid_layout_width"], true)
	mei.zulip(200, "PATCH", "/settings", form("color_scheme", "1"))
	ada.zulip(200, "PATCH", "/settings", form("target_users", target, "color_scheme", "3", "fluid_layout_width", "false"))
	got = state()
	equal(t, "reset by person", got["color_scheme"], float64(1))
	equal(t, "admin may edit again", got["fluid_layout_width"], false)
}

func TestMutedPeople(t *testing.T) {
	s, ada, mei, noam, noamID := newPeopleSite(t)
	ch := s.newChannel(ada, "Open")
	s.putIn(ch, s.ada, s.mei, noamID)
	ada.say(ch, "Plan", "first")
	ada.tell(s.mei, "before")
	path := "/users/me/muted_users/" + s.ada
	ada.zulip(400, "POST", path, "")
	mei.zulip(200, "POST", path, "")
	mei.zulip(400, "POST", path, "")
	ada.say(ch, "Plan", "@**Mei Tanaka** hello")
	ada.tell(s.mei, "after")
	ada.tell(s.mei+","+noamID, "both")
	unread := `[{"operator":"is","operand":"unread"}]`
	equal(t, "muted", mei.find(unread), "")
	if noam.find(unread) == "" {
		t.Error("another reader lost their unread messages")
	}
	for _, c := range []*client{ada, mei, noam} {
		list := c.zulip(200, "POST", "/register", form("fetch_event_types", `["muted_users"]`)).at("muted_users").([]any)
		equal(t, "private", len(list) > 0, c == mei)
	}
	mei.zulip(200, "DELETE", path, "")
	mei.zulip(400, "DELETE", path, "")
	last := ada.say(ch, "Plan", "last")
	equal(t, "unmuted", mei.find(unread), last)

	// Two who mute each other, one of them away for a while.
	mei.zulip(200, "POST", path, "")
	ada.zulip(200, "POST", "/users/me/muted_users/"+s.mei, "")
	missed := noam.say(ch, "Plan", "for later")
	s.deactivate(s.mei)
	ada.say(ch, "Plan", "while away")
	s.exec("UPDATE users SET active=true WHERE user_id=$1", s.mei)
	mei = s.signIn("mei@example.com")
	equal(t, "what was unread before", mei.find(unread), missed)
	mei.say(ch, "Plan", "back")
	equal(t, "the other", ada.find(unread), missed)
}

// Choosing the language that someone has anyway is a choice too.
func TestLanguageIsAChoice(t *testing.T) {
	s, ada, _, _, _ := newPeopleSite(t)
	s.exec("UPDATE users SET language='en' WHERE user_id=$1", s.mei)
	ada.zulip(200, "PATCH", "/settings", form("target_users", `{"user_ids":[`+s.mei+`],"skip_if_already_edited":true}`, "default_language", "de"))
	equal(t, "language", s.one("SELECT language FROM users WHERE user_id=$1", s.mei), "en")
}

func TestFollowPolicies(t *testing.T) {
	s, ada, mei, _, _ := newPeopleSite(t)
	ch := s.newChannel(ada, "Open")
	s.putIn(ch, s.ada, s.mei)
	s.exec("UPDATE subscriptions SET muted=true WHERE user_id=$1", s.mei)
	for _, p := range []string{"1", "2", "3", "4"} {
		for _, follow := range []bool{true, false} {
			f, u, want := "4", p, "2"
			if follow {
				f, u, want = p, "4", "3"
			}
			mei.zulip(200, "PATCH", "/settings", form("automatically_follow_topics_policy", f, "automatically_unmute_topics_in_muted_streams_policy", u))
			for _, prefix := range []string{"old", "new"} {
				topic := prefix + f + u
				if prefix == "old" {
					ada.say(ch, topic, "first")
				}
				mei.say(ch, topic, "next")
				got := s.one("SELECT coalesce((SELECT policy::text FROM user_topics WHERE user_id=$1 AND topic=$2),'')", s.mei, topic)
				expected := want
				if p == "4" || p == "3" && prefix == "old" {
					expected = ""
				}
				equal(t, topic, got, expected)
			}
		}
	}
}

func TestTargetSettings(t *testing.T) {
	s, ada, mei, _, id := newPeopleSite(t)
	inner := s.newGroup(ada, "Inner", "members=["+id+"]")
	outer := s.newGroup(ada, "Outer", "subgroups=["+inner+"]")
	s.deactivate(id)
	targets := `{"group_ids":[` + outer + `],"user_ids":[` + s.mei + `],"skip_if_already_edited":false}`
	for _, bad := range []string{`{}`, `{"user_ids":[1]}`, `{"user_ids":[],"skip_if_already_edited":true}`, `{"user_ids":[-1],"skip_if_already_edited":false}`, `{"group_ids":[-1],"skip_if_already_edited":true}`} {
		ada.zulip(400, "PATCH", "/settings", form("target_users", bad, "color_scheme", "3"))
	}
	for _, k := range []string{"allow_private_data_export", "enable_digest_emails", "enable_login_emails", "enable_marketing_emails", "send_stream_typing_notifications", "send_private_typing_notifications", "send_read_receipts", "presence_enabled", "timezone", "email_address_visibility", "full_name"} {
		v := "false"
		if k == "email_address_visibility" {
			v = "1"
		}
		ada.zulip(400, "PATCH", "/settings", form("target_users", targets, k, v))
	}
	ada.zulip(200, "PATCH", "/settings", form("target_users", targets, "color_scheme", "3"))
	equal(t, "nested", s.one("SELECT settings->>'color_scheme' FROM users WHERE user_id=$1", id), "3")
	equal(t, "history", s.count("SELECT count(*) FROM audit_entries WHERE object_type='user_settings'"), 2)
	for _, k := range []string{"email", "new_password", "old_password"} {
		mei.zulip(400, "PATCH", "/settings", form(k, "invalid", "color_scheme", "1"))
	}
	mei.zulip(200, "PATCH", "/settings", form("full_name", "New Name", "default_language", "de", "email_address_visibility", "5", "timezone", "Europe/Berlin", "color_scheme", "1"))
	equal(t, "existing columns", s.one("SELECT display_name||':'||language||':'||email_visibility||':'||time_zone||':'||settings FROM users WHERE user_id=$1", s.mei), "New Name:de:5:Europe/Berlin:{}")
}

// Use the contract as the checklist so a missing setting fails the test too.
func TestEverySetting(t *testing.T) {
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	var ops []struct {
		ID     string
		Fields map[string]struct {
			Types []string
			Enum  []any
		}
	}
	readJSON(t, "../zulipapi/operations.json", &ops)
	for _, op := range ops {
		path, kind := "/settings", "user_settings"
		switch op.ID {
		case "update-settings":
		case "update-realm-user-settings-defaults":
			path, kind = "/realm/user_settings_defaults", "realm_user_settings_defaults"
		default:
			continue
		}
		state := func() object {
			return ada.zulip(200, "POST", "/register", form("fetch_event_types", `["`+kind+`"]`)).at(kind).(object)
		}
		before := state()
		var pairs []string
		want := object{}
		for k, f := range op.Fields {
			switch k {
			case "target_users", "email", "old_password", "new_password", "full_name":
				continue
			}
			initial, ok := before[k]
			if !ok {
				t.Fatalf("missing %s", k)
			}
			bad := []string{"null", "[]", "{}", "1.5", "wrong"}
			var good any
			switch f.Types[0] {
			case "boolean":
				good = !initial.(bool)
				bad = append(bad, "1", `"true"`)
			case "integer":
				good = float64(22)
				if len(f.Enum) > 0 {
					good = f.Enum[0]
					if good == initial {
						good = f.Enum[1]
					}
				}
				bad = append(bad, "true", "-1", "604801", `"1"`)
			case "string":
				good = map[string]string{"default_language": "de", "timezone": "Asia/Tokyo", "notification_sound": "ding", "emojiset": "text", "web_home_view": "recent", "web_animate_image_previews": "never", "resolved_topic_notice_auto_read_policy": "always"}[k]
				bad = append(bad, "true", "1")
			}
			for _, v := range bad {
				ada.zulip(400, "PATCH", path, form(k, v))
			}
			want[k] = good
			pairs = append(pairs, k, fmt.Sprint(good))
		}
		ada.zulip(200, "PATCH", path, form(pairs...))
		after := state()
		for k, v := range want {
			equal(t, k, after[k], v)
		}
	}
}

func TestAccountDefaults(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	equal(t, "owner", s.one("SELECT settings::text||':'||email_visibility FROM users WHERE user_id=$1", s.ada), "{}:3")
	ada.invite(200, "kim@example.com")
	token := ada.copyLink(s.invitation("kim@example.com"))
	ada.zulip(200, "PATCH", "/realm/user_settings_defaults", form("enter_sends", "false", "email_address_visibility", "2"))
	s.anonymous().want(204, "POST", joinPath, joining(token, "Kim"))
	s.exec("UPDATE users SET can_create_users=true WHERE user_id=$1", s.ada)
	ada.zulip(200, "POST", "/users", form("email", "new@example.com", "full_name", "New", "password", password))
	ada.want(204, "PUT", settingsPath, `{"passwords":true,"accountDomains":[{"domain":"example.com","provider":"main"}]}`)
	c := s.anonymous()
	path, _ := p.start(t, c, "new")
	finishOIDC(t, c, path, oidcDest)
	ada.zulip(200, "PATCH", "/realm/user_settings_defaults", form("enter_sends", "true", "email_address_visibility", "3"))
	equal(t, "copied once", s.count(`SELECT count(*) FROM users WHERE settings='{"enter_sends":false}' AND email_visibility=2`), 3)
}

func TestGuestSettings(t *testing.T) {
	s := newSite(t)
	id := s.addUser("guest@example.com", "Guest", auth.Guest)
	guest := s.signIn("guest@example.com")
	guest.zulip(200, "PATCH", "/settings", form("color_scheme", "2"))
	guest.zulip(400, "PATCH", "/realm/user_settings_defaults", form("color_scheme", "3"))
	guest.zulip(400, "PATCH", "/settings", form("target_users", `{"user_ids":[`+s.ada+`],"skip_if_already_edited":false}`, "color_scheme", "3"))
	guest.zulip(200, "POST", "/users/me/muted_users/"+s.ada, "")
	guest.want(204, "PUT", "/whisperwell/1/language", `"de"`)
	ada := s.signIn("ada@example.com")
	ada.zulip(200, "PATCH", "/settings", form("target_users", `{"user_ids":[`+id+`],"skip_if_already_edited":true}`, "default_language", "fr"))
	equal(t, "language page", s.one("SELECT language FROM users WHERE user_id=$1", id), "de")
}
