package server

import (
	"fmt"
	"sync"
	"testing"
)

const report = "/users/me/presence"
const switchPresence = "/whisperwell/1/presence"

func TestPresence(t *testing.T) {
	s, ada, mei, guest, id := newPeopleSite(t)
	s.exec("UPDATE users SET role=600 WHERE user_id=$1", id)
	s.exec("UPDATE subscriptions SET active=false WHERE user_id=$1", id)
	equal(t, "status", mei.zulip(400, "POST", report, "status=away").at("msg"), "Invalid status: away")
	first := mei.zulip(200, "POST", report, "status=active&last_update_id=-1")
	equal(t, "active", first.at("presences", s.mei, "active_timestamp"), first.at("presences", s.mei, "idle_timestamp"))
	since := fmt.Sprintf("&last_update_id=%.0f", first.at("presence_last_update_id"))
	next := mei.zulip(200, "POST", report, "status=active"+since)
	equal(t, "unchanged", len(next.at("presences").(object)), 0)
	equal(t, "cursor", next.at("presence_last_update_id"), first.at("presence_last_update_id"))
	path := "/users/" + s.mei + "/presence"
	guest.zulip(400, "GET", path, "")
	equal(t, "hidden", len(guest.zulip(200, "GET", "/realm/presence", "").at("presences").(object)), 0)
	ch := s.newChannel(ada, "Shared")
	s.putIn(ch, s.mei, id)
	equal(t, "shared", guest.zulip(200, "GET", path, "").at("presence", "website", "status"), "active")
	ada.zulip(400, "GET", "/users/mei@example.com/presence", "")
	equal(t, "slim", len(ada.zulip(200, "POST", "/register", "slim_presence=true").at("presences", s.mei).(object)), 2)
	equal(t, "no history", len(ada.zulip(200, "POST", "/register", "presence_history_limit_days=0").at("presences").(object)), 0)
	mei.zulip(200, "PATCH", "/settings", "presence_enabled=false")
	mei.zulip(200, "POST", report, "status=active&ping_only=true")
	ada.zulip(400, "GET", path, "")
	mei.want(403, "PUT", switchPresence, `{"disabled":true}`)
	ada.want(204, "PUT", switchPresence, `{"disabled":true}`)
	equal(t, "disabled", ada.zulip(200, "POST", "/register", "").at("realm_presence_disabled"), true)
	equal(t, "admin", ada.want(200, "GET", permissionsPath, "").at("presenceDisabled"), true)
	equal(t, "reset cursor", ada.zulip(200, "POST", report, "status=active&last_update_id=5").at("presence_last_update_id"), float64(-1))
	equal(t, "deleted", s.one("SELECT count(*)::text FROM presence"), "0")
}

func TestPresenceEvents(t *testing.T) {
	s, ada, mei, guest, id := newPeopleSite(t)
	s.exec("UPDATE users SET role=600 WHERE user_id=$1", id)
	s.exec("UPDATE subscriptions SET active=false WHERE user_id=$1", id)
	register := func(c *client, modern bool) reply {
		return c.zulip(200, "POST", "/register", form("event_types", `["presence","realm"]`, "client_capabilities", fmt.Sprintf(`{"simplified_presence_events":%t}`, modern)))
	}
	old, modern, hidden := register(ada, false), register(ada, true), register(guest, true)
	mei.zulip(200, "POST", report, "status=active&ping_only=true")
	mei.zulip(200, "POST", report, "status=idle&ping_only=true")
	// The realm event marks the end, even for someone who gets no presence.
	s.exec("SELECT tell_everyone('realm','update',NULL,'presence_disabled')")
	read := func(c *client, q reply) []object {
		var found []object
		last := number(q.at("last_event_id"))
		for {
			r := c.zulip(200, "GET", "/events?"+form("queue_id", q.at("queue_id").(string), "last_event_id", last), "")
			for _, raw := range r.at("events").([]any) {
				e := raw.(object)
				last = number(e["id"])
				switch e["type"] {
				case "realm":
					return found
				case "presence":
					found = append(found, e)
				}
			}
		}
	}
	legacy := read(ada, old)
	equal(t, "one event", len(legacy), 1)
	equal(t, "person", legacy[0]["user_id"], s.mei)
	equal(t, "address", legacy[0]["email"], "user"+s.mei+"@whisperwell.invalid")
	equal(t, "modern", len(read(ada, modern)[0]["presences"].(object)[s.mei].(object)), 2)
	equal(t, "guest", len(read(guest, hidden)), 0)
}

func TestPresenceSince(t *testing.T) {
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.zulip(200, "PATCH", "/settings", "presence_enabled=false")
	const n = 101
	s.exec("INSERT INTO users(email,display_name,password_hash) SELECT i||'@example.com','Test','' FROM generate_series(1,101) i")
	start := s.count("SELECT min(user_id) FROM users WHERE email='1@example.com'")
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if _, err := s.db.Exec(t.Context(), "SELECT report_presence($1,true)", start+i); err != nil {
				t.Error(err)
			}
		})
	}
	seen := map[string]bool{}
	since := "-1"
	fetch := func() {
		r := ada.zulip(200, "POST", report, "status=idle&last_update_id="+since)
		for id := range r.at("presences").(object) {
			if seen[id] {
				t.Fatalf("duplicate %s", id)
			}
			seen[id] = true
		}
		since = number(r.at("presence_last_update_id"))
	}
	fetch()
	wg.Wait()
	fetch()
	equal(t, "all reports", len(seen), n)
	equal(t, "no events", s.count("SELECT count(*) FROM events WHERE kind='presence'"), 0)
}

func TestPresenceOff(t *testing.T) {
	s, ada, mei, _, _ := newPeopleSite(t)
	for _, personal := range []bool{true, false} {
		mei.zulip(200, "PATCH", "/settings", "presence_enabled=true")
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				if status, err := mei.send("POST", "/json"+report, "status=active&ping_only=true"); err != nil || status != 200 {
					t.Errorf("report: %d %v", status, err)
				}
			})
		}
		if personal {
			mei.zulip(200, "PATCH", "/settings", "presence_enabled=false")
		} else {
			ada.want(204, "PUT", switchPresence, `{"disabled":true}`)
		}
		wg.Wait()
		equal(t, "off", s.count("SELECT count(*) FROM presence"), 0)
	}
}

func TestPresenceHistory(t *testing.T) {
	s, ada, mei, other, id := newPeopleSite(t)
	mei.zulip(200, "PATCH", "/settings", "email_address_visibility=1")
	mei.zulip(200, "POST", report, "status=active&ping_only=true")
	address := "/users/Mei@example.com/presence"
	ada.zulip(200, "GET", address, "").at("presence", "website")
	ada.zulip(200, "GET", "/users/user"+s.mei+"@whisperwell.invalid/presence", "")
	s.exec("UPDATE presence SET last_active=now()-interval '61 seconds',connected=now()")
	equal(t, "a late report", ada.zulip(200, "GET", address, "").at("presence", "website", "status"), "active")
	s.exec("UPDATE presence SET last_active=now()-interval '16 days',connected=now()-interval '15 days'")
	equal(t, "offline", ada.zulip(200, "GET", address, "").at("presence", "aggregated", "status"), "offline")
	equal(t, "two weeks", len(ada.zulip(200, "GET", "/realm/presence", "").at("presences").(object)), 0)
	equal(t, "more history", ada.zulip(200, "POST", "/register", "presence_history_limit_days=30").at("presences", "mei@example.com", "website", "status"), "idle")
	mei.zulip(200, "POST", report, "status=idle&ping_only=true")
	equal(t, "still idle", ada.zulip(200, "GET", address, "").at("presence", "aggregated", "status"), "idle")
	mei.zulip(200, "POST", report, "status=active&ping_only=true")
	equal(t, "active", ada.zulip(200, "GET", address, "").at("presence", "aggregated", "status"), "active")
	s.deactivate(s.mei)
	equal(t, "deactivated", ada.zulip(400, "GET", address, "").at("msg"), "No such user")
	token := other.key("noam@example.com")
	s.exec("UPDATE users SET bot_type=1 WHERE user_id=$1", id)
	token.zulip(400, "POST", report, "status=active")
	equal(t, "bot", ada.zulip(400, "GET", "/users/"+id+"/presence", "").at("msg"), "Presence is not supported for bot users.")
	equal(t, "nothing left", s.count("SELECT count(*) FROM presence"), 0)
}
