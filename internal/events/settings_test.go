package events_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestSettingsEvents(t *testing.T) {
	db := storetest.New(t)
	ada, mei := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member)
	ch := channel(t, db, "Open", false, true, ada, mei)
	n := serve(t, db)
	types := `["user_settings","muted_users","message","realm_user_settings_defaults"]`
	own := mei.register(t, n, "event_types", types)
	other := ada.register(t, n, "event_types", types)
	equal(t, "settings", mei.do(t, n, "PATCH", "/settings", "color_scheme", "2", "enable_sounds", "false").Status, 200)
	path := fmt.Sprintf("/users/me/muted_users/%d", ada.id)
	equal(t, "mute", mei.do(t, n, "POST", path).Status, 200)
	ada.say(t, n, ch, "Plan", "hello")
	equal(t, "unmute", mei.do(t, n, "DELETE", path).Status, 200)
	equal(t, "defaults", ada.do(t, n, "PATCH", "/realm/user_settings_defaults", "enter_sends", "false").Status, 200)
	for _, q := range []reply{own, other} {
		p := mei
		if q.Queue == other.Queue {
			p = ada
		}
		var kinds []string
		for !slices.Contains(kinds, "realm_user_settings_defaults") {
			r := p.events(t, n, q.Queue, q.Last)
			equal(t, "events", r.Status, 200)
			for _, e := range r.Events {
				q.Last = e.ID
				if e.Type == "heartbeat" {
					continue
				}
				if e.Type == "message" && p == mei && !slices.Contains(e.Flags, "read") {
					t.Fatal("muted message arrived unread")
				}
				kinds = append(kinds, e.Type)
			}
		}
		want := []string{"user_settings", "user_settings", "muted_users", "message", "muted_users", "realm_user_settings_defaults"}
		if p == ada {
			want = []string{"message", "realm_user_settings_defaults"}
		}
		slices.Sort(kinds)
		slices.Sort(want)
		if !slices.Equal(kinds, want) {
			t.Errorf("got %v want %v", kinds, want)
		}
	}
}
