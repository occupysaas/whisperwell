package events_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

type object = map[string]any

// call sends a request and returns the status and the answer as it is.
func (p person) call(t *testing.T, n *node, method, path string, values object) (int, object) {
	t.Helper()
	form := url.Values{}
	for name, value := range values {
		data, _ := json.Marshal(value)
		if text, ok := value.(string); ok {
			data = []byte(text)
		}
		form.Set(name, string(data))
	}
	target, body := n.url+"/api/v1/"+path, strings.NewReader("")
	if method == "GET" {
		target += "?" + form.Encode()
	} else {
		body = strings.NewReader(form.Encode())
	}
	r, err := http.NewRequestWithContext(t.Context(), method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	r.SetBasicAuth(p.email, p.key)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = answer.Body.Close() }()
	var out object
	if err := json.NewDecoder(answer.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if answer.StatusCode >= 500 {
		t.Fatalf("%s %s %v: %d %v", method, path, values, answer.StatusCode, out)
	}
	return answer.StatusCode, out
}

func number(v any) int64 { return int64(v.(float64)) }

// program keeps what a program knows about channels, only from events.
type program struct {
	who             person
	db              *pgxpool.Pool
	archived        bool
	queue           string
	last            int64
	known           map[int64]object // each with "inside" and "subscribers"
	folders         map[int64]object
	order, defaults []int64
	people, groups  map[int64]object
	permissions     object
	deactivated     bool // it knows groups that are turned off
	unread, starred map[int64]bool
	topics          map[string]int64 // what they set for a topic, by channel and topic
	seen            []string
}

var allKinds = []string{"stream", "subscription", "channel_folder", "channel_folders", "default_streams", "realm_user", "realm_user_groups", "user_group", "realm", "invites_changed", "message", "update_message_flags", "starred_messages", "user_topic", "muted_topics"}

// begin registers and takes the state.
func begin(t *testing.T, n *node, db *pgxpool.Pool, who person, archived bool) *program {
	t.Helper()
	status, state := who.call(t, n, "POST", "register", object{"event_types": allKinds, "include_subscribers": true, "client_capabilities": object{"archived_channels": archived, "include_deactivated_groups": archived, "notification_settings_null": true}})
	if status != 200 {
		t.Fatal(state)
	}
	p := &program{who: who, db: db, archived: archived, queue: state["queue_id"].(string), last: number(state["last_event_id"]), known: map[int64]object{}, folders: map[int64]object{},
		people: map[int64]object{}, groups: map[int64]object{}, permissions: object{}, deactivated: archived, unread: map[int64]bool{}, starred: map[int64]bool{}, topics: map[string]int64{}}
	for _, one := range state["user_topics"].([]any) {
		p.topic(one.(object))
	}
	for _, kind := range []string{"streams", "pms", "huddles"} {
		for _, one := range state["unread_msgs"].(object)[kind].([]any) {
			mark(p.unread, one.(object)["unread_message_ids"], true)
		}
	}
	mark(p.starred, state["starred_messages"], true)
	for _, name := range []string{"subscriptions", "unsubscribed", "never_subscribed"} {
		for _, one := range state[name].([]any) {
			p.learn(one.(object), name == "subscriptions")
		}
	}
	for _, one := range state["channel_folders"].([]any) {
		p.folder(one.(object))
	}
	p.defaults = numbers(state["realm_default_streams"])
	for _, name := range []string{"realm_users", "realm_non_active_users"} {
		for _, one := range state[name].([]any) {
			one.(object)["is_active"] = name == "realm_users"
			p.people[number(one.(object)["user_id"])] = one.(object)
			delete(one.(object), "profile_data")
		}
	}
	for _, one := range state["realm_user_groups"].([]any) {
		p.group(one.(object))
	}
	for name, value := range state {
		if name = strings.TrimPrefix(name, "realm_"); strings.HasPrefix(name, "can_") && strings.HasSuffix(name, "_group") || slices.Contains([]string{"can_create_groups", "can_manage_all_groups", "authentication_methods", "invite_required"}, name) {
			p.permissions[name] = value
		}
	}
	return p
}

func (p *program) topic(one object) {
	name := fmt.Sprint(one["stream_id"], " ", strings.ToLower(one["topic_name"].(string)))
	if delete(p.topics, name); number(one["visibility_policy"]) != 0 {
		p.topics[name] = number(one["visibility_policy"])
	}
}

func (p *program) group(one object) {
	one = maps.Clone(one)
	for _, list := range []string{"members", "direct_subgroup_ids"} {
		set := map[int64]bool{}
		for _, id := range numbers(one[list]) {
			set[id] = true
		}
		one[list] = set
	}
	p.groups[number(one["id"])] = one
}

// without takes someone whose account is off out of a setting that names people.
func without(setting any, id int64) any {
	some, _ := setting.(object)
	named, ok := some["direct_members"].([]any)
	if !ok {
		return setting // a group, or no permission at all
	}
	some = maps.Clone(some)
	some["direct_members"] = slices.DeleteFunc(slices.Clone(named), func(one any) bool { return number(one) == id })
	return some
}

func mark(set map[int64]bool, list any, there bool) {
	for _, id := range numbers(list) {
		if delete(set, id); there {
			set[id] = true
		}
	}
}

// hearMessages is hear for messages and their flags.
func (p *program) hearMessages(e object) error {
	if e["type"] == "message" {
		if flags := e["flags"].([]any); !slices.Contains(flags, any("read")) {
			p.unread[number(e["message"].(object)["id"])] = true
		}
		return nil
	}
	if e["type"] == "user_topic" {
		p.topic(e)
		return nil
	}
	add, ids := e["op"] == "add", e["messages"]
	switch {
	case e["flag"] == "starred":
		mark(p.starred, ids, add)
	case e["flag"] != "read":
		return fmt.Errorf("another flag: %v", e)
	default:
		if details, _ := e["message_details"].(object); !add && len(details) != len(numbers(ids)) {
			return fmt.Errorf("details are missing: %v", e)
		}
		mark(p.unread, ids, !add)
	}
	return nil
}

// hearPeople is hear for everything but channels.
func (p *program) hearPeople(e object) error {
	switch what := fmt.Sprint(e["type"], " ", e["op"]); what {
	case "realm_user add":
		one := e["person"].(object)
		p.people[number(one["user_id"])] = one
	case "realm_user update":
		change := e["person"].(object)
		id := number(change["user_id"])
		one := p.people[id]
		if one == nil {
			return fmt.Errorf("%v about someone who isn't known", e)
		}
		for name, value := range change {
			switch name {
			case "new_email":
				one["email"] = value
			case "role":
				one["role"], one["is_owner"], one["is_admin"], one["is_guest"] = value, number(value) == 100, number(value) <= 200, number(value) == 600
			default:
				one[name] = value
			}
		}
		if change["is_active"] == false {
			for _, group := range p.groups {
				delete(group["members"].(map[int64]bool), id)
				for name, value := range group {
					group[name] = without(value, id)
				}
			}
			for name, value := range p.permissions {
				p.permissions[name] = without(value, id)
			}
		}
	case "user_group add":
		p.group(e["group"].(object))
	case "user_group remove":
		delete(p.groups, number(e["group_id"]))
	case "user_group update", "user_group add_members", "user_group remove_members", "user_group add_subgroups", "user_group remove_subgroups":
		one := p.groups[number(e["group_id"])]
		if one == nil {
			if p.deactivated {
				return fmt.Errorf("%v about a group that isn't known", e)
			}
			return nil // it's turned off
		}
		for name, value := range map[string]any{"members": e["user_ids"], "direct_subgroup_ids": e["direct_subgroup_ids"]} {
			if value == nil {
				continue
			}
			for _, id := range numbers(value) {
				if strings.HasPrefix(e["op"].(string), "add") {
					if one[name].(map[int64]bool)[id] {
						return fmt.Errorf("%v: %d is in it already", e, id) // some programs would have it twice
					}
					one[name].(map[int64]bool)[id] = true
				} else {
					delete(one[name].(map[int64]bool), id)
				}
			}
		}
		if data, ok := e["data"].(object); ok {
			maps.Copy(one, data)
		}
	case "realm update_dict":
		maps.Copy(p.permissions, e["data"].(object))
	case "realm update":
		p.permissions[e["property"].(string)] = e["value"]
	case "message <nil>", "user_topic <nil>", "update_message_flags add", "update_message_flags remove":
		return p.hearMessages(e)
	case "invites_changed <nil>", "heartbeat <nil>":
	default:
		return fmt.Errorf("an event of another kind: %v", e)
	}
	return nil
}

// invite saves a link for several people. The operation for it needs email.
func invite(t *testing.T, db *pgxpool.Pool, by int64) {
	t.Helper()
	exec(t, db, `INSERT INTO invitations (several, role, invited_by, token_hash, token, channels, default_channels)
		VALUES (true, 400, $1, sha256(gen_random_uuid()::text::bytea), 'x', '{}', false)`, by)
}

// blocked waits until something waits for the lock on the administration.
// blocked waits until someone waits for a lock: an advisory one, or transactionid for a row.
func blocked(t *testing.T, db *pgxpool.Pool, lock string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ids(t, db, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event = $1", lock)[0] == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the other one doesn't wait")
		}
	}
}

// Changes that random ones rarely meet.
func TestChannelChanges(t *testing.T) {
	db := storetest.New(t)
	n := serve(t, db)
	ada, mei, zoe := add(t, db, "ada", auth.Owner), add(t, db, "mei", auth.Member), add(t, db, "zoe", auth.Member)
	did := func(status int, answer object) object {
		t.Helper()
		if status != 200 {
			t.Fatal(answer)
		}
		return answer
	}
	id := number(did(ada.call(t, n, "POST", "channels/create", object{"name": "Tea", "subscribers": []int64{ada.id},
		"can_send_message_group": object{"direct_members": []int64{ada.id, zoe.id}, "direct_subgroups": []int64{}}}))["id"])

	t.Run("folders in another order, and then a new one", func(t *testing.T) {
		first := number(did(ada.call(t, n, "POST", "channel_folders/create", object{"name": "One"}))["channel_folder_id"])
		second := number(did(ada.call(t, n, "POST", "channel_folders/create", object{"name": "Two"}))["channel_folder_id"])
		p := begin(t, n, db, mei, true)
		did(ada.call(t, n, "PATCH", "channel_folders", object{"order": []int64{second, first}}))
		did(ada.call(t, n, "POST", "channel_folders/create", object{"name": "Three"}))
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("a name and someone in a setting at once", func(t *testing.T) {
		p := begin(t, n, db, mei, true)
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for sql, arg := range map[string]int64{"UPDATE channels SET name = 'Coffee' WHERE channel_id = $1": id, "UPDATE users SET active = false WHERE user_id = $1": zoe.id} {
			if _, err := tx.Exec(t.Context(), sql, arg); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("a role that sees other addresses", func(t *testing.T) {
		p := begin(t, n, db, mei, true)
		seen := func() any { return p.people[ada.id]["delivery_email"] }
		equal(t, "before", seen(), any(nil))
		did(ada.call(t, n, "PATCH", fmt.Sprint("users/", mei.id), object{"role": 200}))
		settled(t, db)
		p.same(t, n, nil)
		equal(t, "as an administrator", seen(), any(ada.email))
		did(ada.call(t, n, "PATCH", fmt.Sprint("users/", mei.id), object{"role": 400}))
		settled(t, db)
		p.same(t, n, nil)
		equal(t, "afterwards", seen(), any(nil))
	})
	t.Run("a role that ends before its addresses are sent", func(t *testing.T) {
		p := begin(t, n, db, mei, true)
		for _, role := range []int{200, 400} {
			exec(t, db, "UPDATE users SET role = $2 WHERE user_id = $1", mei.id, role)
		}
		settled(t, db)
		p.same(t, n, nil)
		if heard := strings.Join(p.seen, " "); strings.Contains(heard, ada.email) {
			t.Error("Mei heard an address that she may not see:", heard)
		}
	})
	t.Run("an account that ends, leaves a group and comes back meanwhile", func(t *testing.T) {
		exec(t, db, "UPDATE users SET active = true WHERE user_id = $1", zoe.id)
		group := number(did(ada.call(t, n, "POST", "user_groups/create", object{"name": "Crew", "description": "", "members": []int64{zoe.id, ada.id}}))["group_id"])
		settled(t, db)
		p := begin(t, n, db, mei, true)
		exec(t, db, "UPDATE users SET active = false WHERE user_id = $1", zoe.id)
		exec(t, db, "DELETE FROM group_members WHERE user_id = $1 AND group_id = $2", zoe.id, group)
		exec(t, db, "UPDATE users SET active = true WHERE user_id = $1", zoe.id)
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("an account that ends and comes back at once", func(t *testing.T) {
		group := number(did(ada.call(t, n, "POST", "user_groups/create", object{"name": "Deck", "description": "", "members": []int64{zoe.id, ada.id},
			"can_mention_group": object{"direct_members": []int64{zoe.id}, "direct_subgroups": []int64{}}}))["group_id"])
		settled(t, db)
		p := begin(t, n, db, mei, true)
		exec(t, db, fmt.Sprintf(`DO $$ BEGIN
			UPDATE users SET active = false WHERE user_id = %[1]d;
			UPDATE users SET active = true WHERE user_id = %[1]d;
		END $$`, zoe.id))
		settled(t, db)
		p.same(t, n, nil)
		exec(t, db, fmt.Sprintf(`DO $$ BEGIN
			UPDATE users SET active = false WHERE user_id = %[1]d;
			DELETE FROM group_members WHERE user_id = %[1]d AND group_id = %[2]d;
			UPDATE users SET active = true WHERE user_id = %[1]d;
		END $$`, zoe.id, group))
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("a group that comes back with other people", func(t *testing.T) {
		inner := number(did(ada.call(t, n, "POST", "user_groups/create", object{"name": "Inner", "description": "", "members": []int64{}}))["group_id"])
		group := number(did(ada.call(t, n, "POST", "user_groups/create", object{"name": "Back", "description": "", "members": []int64{zoe.id, ada.id}}))["group_id"])
		did(ada.call(t, n, "POST", fmt.Sprint("user_groups/", group, "/deactivate"), object{}))
		settled(t, db)
		knows, forgets := begin(t, n, db, mei, true), begin(t, n, db, mei, false)
		exec(t, db, fmt.Sprintf(`DO $$ BEGIN
			UPDATE groups SET deactivated = false WHERE group_id = %[1]d;
			INSERT INTO group_members (group_id, user_id) VALUES (%[1]d, %[2]d);
			DELETE FROM group_members WHERE group_id = %[1]d AND user_id = %[3]d;
			INSERT INTO group_groups (group_id, inside) VALUES (%[1]d, %[4]d);
		END $$`, group, mei.id, zoe.id, inner))
		settled(t, db)
		knows.same(t, n, nil)
		forgets.same(t, n, nil)
	})
	t.Run("a new group that changes at once", func(t *testing.T) {
		p := begin(t, n, db, mei, true)
		group := number(did(ada.call(t, n, "POST", "user_groups/create", object{"name": "New", "description": "", "members": []int64{ada.id}}))["group_id"])
		did(ada.call(t, n, "POST", fmt.Sprint("user_groups/", group, "/members"), object{"add": []int64{mei.id}, "delete": []int64{ada.id}}))
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("other ways to sign in", func(t *testing.T) {
		p := begin(t, n, db, mei, true)
		for _, change := range []string{"INSERT INTO account_domains (domain, provider) VALUES ('example.com', 'main')", "DELETE FROM account_domains"} {
			exec(t, db, "UPDATE sign_in_settings SET passwords = NOT passwords")
			exec(t, db, change)
			settled(t, db)
			p.same(t, n, nil)
		}
	})
	t.Run("a role and an address at the same moment", func(t *testing.T) {
		exec(t, db, "UPDATE users SET email_visibility = 2 WHERE user_id = $1", zoe.id)
		settled(t, db)
		p := begin(t, n, db, mei, true)
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if _, err := tx.Exec(t.Context(), "UPDATE users SET role = 600 WHERE user_id = $1", mei.id); err != nil {
			t.Fatal(err)
		}
		other := make(chan error, 1)
		go func() {
			_, err := db.Exec(t.Context(), "UPDATE users SET email_visibility = 3 WHERE user_id = $1", zoe.id)
			other <- err
		}()
		blocked(t, db, "advisory")
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-other; err != nil {
			t.Fatal(err)
		}
		settled(t, db)
		p.same(t, n, nil)
		exec(t, db, "UPDATE users SET role = 400 WHERE user_id = $1", mei.id)
	})
	t.Run("topics of a channel that comes back", func(t *testing.T) {
		_, made := ada.call(t, n, "POST", "channels/create", object{"name": "coming back", "subscribers": []int64{ada.id, mei.id}})
		channel := number(made["id"])
		if status, answer := mei.call(t, n, "POST", "user_topics", object{"stream_id": channel, "topic": "Plan", "visibility_policy": 1}); status != 200 {
			t.Fatal(answer)
		}
		exec(t, db, "UPDATE channels SET archived = true WHERE channel_id = $1", channel)
		settled(t, db)
		p := begin(t, n, db, mei, false)
		exec(t, db, "UPDATE channels SET archived = false WHERE channel_id = $1", channel)
		settled(t, db)
		if p.same(t, n, nil); len(p.topics) != 1 {
			t.Fatal(p.topics)
		}
		created := slices.IndexFunc(p.seen, func(e string) bool { return strings.Contains(e, "op:create") })
		if told := slices.IndexFunc(p.seen, func(e string) bool { return strings.Contains(e, "type:user_topic") }); created < 0 || told < created {
			t.Fatal("the topic comes before its channel", p.seen)
		}
	})
	t.Run("a history closes over unread messages", func(t *testing.T) {
		_, made := ada.call(t, n, "POST", "channels/create", object{"name": "closing", "subscribers": []int64{ada.id}})
		channel := number(made["id"])
		_, sent := ada.call(t, n, "POST", "messages", object{"type": "stream", "to": channel, "topic": "x", "content": "x"})
		old := number(sent["id"])
		exec(t, db, "SELECT join_channels(ARRAY[$1::bigint], ARRAY[$2::bigint], ARRAY['#000000'])", mei.id, channel)
		settled(t, db)
		quick, late := begin(t, n, db, mei, true), begin(t, n, db, mei, true)
		unread := func() (int, object) {
			return mei.call(t, n, "POST", "messages/flags", object{"messages": []int64{old}, "op": "remove", "flag": "read"})
		}
		if status, answer := unread(); status != 200 {
			t.Fatal(answer)
		}
		settled(t, db)
		if quick.same(t, n, nil); !quick.unread[old] {
			t.Fatal("it isn't unread")
		}
		exec(t, db, "UPDATE channels SET private = true, shared_history = false WHERE channel_id = $1", channel)
		settled(t, db)
		if quick.same(t, n, nil); quick.unread[old] {
			t.Fatal("it's still unread")
		}
		late.same(t, n, nil) // it hears of both only now
		exec(t, db, "UPDATE channels SET private = false, shared_history = true WHERE channel_id = $1", channel)
		settled(t, db)
		quick.same(t, n, nil)
		late.same(t, n, nil)

		// Someone marks it while the history closes.
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if _, err := tx.Exec(t.Context(), "UPDATE channels SET private = true, shared_history = false WHERE channel_id = $1", channel); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { defer close(done); unread() }()
		defer func() { _ = tx.Rollback(t.Context()); <-done }()
		blocked(t, db, "transactionid")
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		<-done
		exec(t, db, "UPDATE channels SET private = false, shared_history = true WHERE channel_id = $1", channel)
		settled(t, db)
		if quick.same(t, n, nil); quick.unread[old] {
			t.Fatal("it was marked although it couldn't be read")
		}
	})
	t.Run("reading everything while someone sends", func(t *testing.T) {
		lobby := ids(t, db, "SELECT min(channel_id) FROM channels")[0]
		exec(t, db, "SELECT join_channels(ARRAY[$1::bigint, $2], ARRAY[$3::bigint], ARRAY['#000000'])", ada.id, mei.id, lobby)
		settled(t, db)
		p := begin(t, n, db, mei, true)
		var all sync.WaitGroup
		for _, sender := range []person{ada, zoe} {
			all.Go(func() {
				for range 40 {
					sender.call(t, n, "POST", "messages", object{"type": "stream", "to": lobby, "topic": "x", "content": "x"})
					sender.call(t, n, "POST", "messages", object{"type": "direct", "to": []int64{mei.id}, "content": "x"})
				}
			})
		}
		all.Go(func() {
			for range 25 {
				mei.call(t, n, "POST", "mark_all_as_read", nil)
				mei.call(t, n, "POST", "mark_stream_as_read", object{"stream_id": lobby})
			}
		})
		all.Wait()
		settled(t, db)
		p.same(t, n, nil)
	})
	t.Run("who hears of invitations", func(t *testing.T) {
		mine, others := begin(t, n, db, ada, true), begin(t, n, db, mei, true)
		invite(t, db, ada.id)
		settled(t, db)
		mine.same(t, n, nil)
		others.same(t, n, nil)
		equal(t, "Ada and Mei", []bool{strings.Contains(fmt.Sprint(mine.seen), "invites_changed"), strings.Contains(fmt.Sprint(others.seen), "invites_changed")}, []bool{true, false})
	})
	t.Run("another version of the server", func(t *testing.T) {
		said := func() int64 { return ids(t, db, "SELECT count(*) FROM events WHERE kind = 'restart'")[0] }
		exec(t, db, "SELECT tell_version('1.0')")
		equal(t, "the first one", said(), 0)
		q := mei.register(t, n, "event_types", `["restart"]`)
		exec(t, db, "SELECT tell_version('1.0')")
		equal(t, "the same", said(), 0)
		exec(t, db, "SELECT tell_version('1.1')")
		equal(t, "another", said(), 1)
		settled(t, db)
		if r := mei.events(t, n, q.Queue, q.Last); len(r.Events) != 1 || r.Events[0].Type != "restart" {
			t.Errorf("after the change: %+v", r)
		}
	})
	t.Run("an account that comes back", func(t *testing.T) {
		exec(t, db, "UPDATE users SET active = true WHERE user_id = $1", zoe.id)
		exec(t, db, "INSERT INTO event_queues (name, user_id, options, started, place, known, lifetime) VALUES ('hers', $1, '{}', 0, 0, '{}', '1 hour')", zoe.id)
		exec(t, db, "UPDATE users SET active = false WHERE user_id = $1", zoe.id)
		equal(t, "queues", ids(t, db, "SELECT count(*) FROM event_queues WHERE user_id = $1", zoe.id), []int64{0})
	})
	t.Run("two changes of one row", func(t *testing.T) {
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtext('account administration'))"); err != nil {
			t.Fatal(err)
		}
		other := make(chan error, 1)
		go func() {
			_, err := db.Exec(t.Context(), "UPDATE channels SET description = 'second' WHERE channel_id = $1", id)
			other <- err
		}()
		blocked(t, db, "advisory")
		if _, err := tx.Exec(t.Context(), "UPDATE channels SET description = 'first' WHERE channel_id = $1", id); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-other; err != nil {
			t.Fatal(err)
		}
	})
}

func numbers(list any) []int64 {
	all := []int64{}
	for _, one := range list.([]any) {
		all = append(all, number(one))
	}
	return all
}

// own is what someone sets for themselves.
var own = []string{"color", "is_muted", "in_home_view", "pin_to_top", "desktop_notifications", "audible_notifications", "push_notifications", "email_notifications", "wildcard_mentions_notify"}

func (p *program) learn(one object, inside bool) {
	one = maps.Clone(one)
	// Clients count them from what they know.
	for _, name := range []string{"subscriber_count", "stream_weekly_traffic", "is_recently_active", "first_message_id"} {
		delete(one, name)
	}
	people := map[int64]bool{}
	if list, ok := one["subscribers"]; ok {
		for _, id := range numbers(list) {
			people[id] = true
		}
	}
	one["subscribers"], one["inside"] = people, inside
	p.known[number(one["stream_id"])] = one
	if !inside {
		p.outside(one)
	}
}

func (p *program) outside(one object) {
	one["inside"] = false
	for _, name := range own {
		delete(one, name)
	}
}

func (p *program) folder(one object) {
	id := number(one["id"])
	one = maps.Clone(one)
	delete(one, "order")
	p.folders[id] = one
	if !slices.Contains(p.order, id) {
		p.order = append(p.order, id)
	}
}

// hear takes one event. It complains about whatever a program can't use.
func (p *program) hear(e object) error {
	what := fmt.Sprint(e["type"], " ", e["op"])
	p.seen = append(p.seen, fmt.Sprint(e))
	find := func(id any) (object, error) {
		one := p.known[number(id)]
		if one == nil {
			return nil, fmt.Errorf("%v about a channel that isn't known", e)
		}
		return one, nil
	}
	switch what {
	case "stream create":
		for _, one := range e["streams"].([]any) {
			p.learn(one.(object), false)
		}
	case "stream delete":
		for _, id := range numbers(e["stream_ids"]) {
			delete(p.known, id)
		}
	case "stream update":
		one, err := find(e["stream_id"])
		if err != nil {
			return err
		}
		one[e["property"].(string)] = e["value"]
		for _, more := range []string{"rendered_description", "history_public_to_subscribers", "is_web_public"} {
			if value, ok := e[more]; ok {
				one[more] = value
			}
		}
	case "subscription add":
		for _, one := range e["subscriptions"].([]any) {
			if _, err := find(one.(object)["stream_id"]); err != nil {
				return err
			}
			p.learn(one.(object), true)
		}
	case "subscription remove":
		for _, one := range e["subscriptions"].([]any) {
			if known := p.known[number(one.(object)["stream_id"])]; known != nil {
				p.outside(known)
				delete(known["subscribers"].(map[int64]bool), p.who.id)
			}
		}
	case "subscription peer_add", "subscription peer_remove":
		for _, id := range numbers(e["stream_ids"]) {
			one, err := find(float64(id))
			if err != nil {
				return err
			}
			for _, person := range numbers(e["user_ids"]) {
				if e["op"] == "peer_add" {
					one["subscribers"].(map[int64]bool)[person] = true
				} else {
					delete(one["subscribers"].(map[int64]bool), person)
				}
			}
		}
	case "subscription update":
		one, err := find(e["stream_id"])
		if err != nil {
			return err
		}
		one[e["property"].(string)] = e["value"]
	case "channel_folder add":
		p.folder(e["channel_folder"].(object))
	case "channel_folder update":
		maps.Copy(p.folders[number(e["channel_folder_id"])], e["data"].(object))
	case "channel_folder reorder":
		p.order = numbers(e["order"])
	case "default_streams <nil>":
		p.defaults = numbers(e["default_streams"])
	default:
		return p.hearPeople(e)
	}
	return nil
}

// listen asks once.
func (p *program) listen(t *testing.T, n *node, block bool) (more bool) {
	t.Helper()
	status, answer := p.who.call(t, n, "GET", "events", object{"queue_id": p.queue, "last_event_id": p.last, "dont_block": !block})
	if status != 200 {
		t.Fatalf("%s, queue %s: %v; there are %d queues, and the log is from %d", p.who.email, p.queue, answer,
			ids(t, p.db, "SELECT count(*) FROM event_queues WHERE name = $1", p.queue)[0], ids(t, p.db, "SELECT removed FROM event_log")[0])
	}
	for _, one := range answer["events"].([]any) {
		e := one.(object)
		if number(e["id"]) <= p.last {
			t.Fatalf("event %v came after %d", e, p.last)
		}
		p.last = number(e["id"])
		if err := p.hear(e); err != nil {
			t.Fatalf("%s: %v\n%s", p.who.email, err, strings.Join(p.seen[max(0, len(p.seen)-12):], "\n"))
		}
		more = more || e["type"] != "heartbeat"
	}
	return more
}

// settled waits until every event has its place.
func settled(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ids(t, db, "SELECT count(*) FROM events WHERE place IS NULL")[0] > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("events have no place")
		}
	}
}

// same compares a program that only listened with one that begins now.
func (p *program) same(t *testing.T, n *node, changes []string) {
	t.Helper()
	fresh := begin(t, n, p.db, p.who, p.archived)
	for p.last < fresh.last { // a heartbeat says how far it is
		p.listen(t, n, true)
	}
	sort.Slice(p.defaults, func(i, j int) bool { return p.defaults[i] < p.defaults[j] })
	// A star stays with a program if its message can't be read any more.
	readable := map[int64]bool{}
	for _, id := range ids(t, p.db, "SELECT may_read($1, $2)", p.who.id, slices.Collect(maps.Keys(p.starred))) {
		readable[id] = true
	}
	// A new program doesn't hear of topics in archived channels.
	topics := maps.Clone(p.topics)
	for _, id := range ids(t, p.db, "SELECT channel_id FROM channels WHERE archived") {
		maps.DeleteFunc(topics, func(name string, _ int64) bool { return strings.HasPrefix(name, fmt.Sprint(id, " ")) })
	}
	for _, part := range []struct {
		name      string
		got, want any
	}{{"channels", p.known, fresh.known}, {"folders", p.folders, fresh.folders}, {"order", p.order, fresh.order}, {"defaults", p.defaults, fresh.defaults}, {"people", p.people, fresh.people}, {"groups", p.groups, fresh.groups}, {"permissions", p.permissions, fresh.permissions}, {"unread messages", p.unread, fresh.unread}, {"stars", readable, fresh.starred}, {"topics", topics, fresh.topics}} {
		if reflect.DeepEqual(part.got, part.want) {
			continue
		}
		if part.name == "channels" {
			for id := range maps.Keys(fresh.known) {
				if p.known[id] == nil {
					t.Errorf("channel %d is missing", id)
					continue
				}
				for field, want := range fresh.known[id] {
					if got := p.known[id][field]; !reflect.DeepEqual(got, want) {
						t.Errorf("channel %d: %s is %v, want %v", id, field, got, want)
					}
				}
			}
			for id := range p.known {
				if fresh.known[id] == nil {
					t.Errorf("channel %d should be gone", id)
				}
			}
		}
		if part.name != "channels" {
			t.Errorf("%s: %v, want %v", part.name, part.got, part.want)
		}
		t.Fatalf("%s (archived %v) has other %s than a new program\nthe last changes:\n%s\nthe last events:\n%s", p.who.email, p.archived, part.name,
			strings.Join(changes[max(0, len(changes)-10):], "\n"), strings.Join(p.seen[max(0, len(p.seen)-15):], "\n"))
	}
	p.who.call(t, n, "DELETE", "events", object{"queue_id": fresh.queue})
}

// TestChannelsStayTrue makes random changes. Programs that only listen, some all the
// time and some with long breaks, always know the same as a new one.
func TestChannelsStayTrue(t *testing.T) {
	for _, part := range []string{"one", "two", "three", "four"} { // at the same time
		t.Run(part, func(t *testing.T) {
			t.Parallel()
			stayTrue(t)
		})
	}
}

func stayTrue(t *testing.T) {
	db := storetest.New(t)
	n := serve(t, db)
	ada := add(t, db, "ada", auth.Owner)
	people := []person{add(t, db, "ines", auth.Administrator), add(t, db, "mei", auth.Member), add(t, db, "noam", auth.Member), add(t, db, "gus", auth.Guest)}
	away := add(t, db, "zoe", auth.Member) // her account is turned off and on
	seed := rand.Uint64()
	t.Log("seed", seed)
	r := rand.New(rand.NewPCG(seed, 1))
	changes := []string{}
	done := map[string]int{}
	do := func(what, method, path string, values object) object {
		status, answer := ada.call(t, n, method, path, values)
		changes = append(changes, fmt.Sprintf("%d %s %s %v", status, method, path, values))
		if status == 200 {
			done[what]++
		}
		return answer
	}
	groups := []int64{}
	for i := range 3 {
		answer := do("group", "POST", "user_groups/create", object{"name": fmt.Sprint("team ", i), "description": "", "members": []int64{people[r.IntN(4)].id}})
		groups = append(groups, number(answer["group_id"]))
	}
	programs := []*program{}
	for _, who := range append([]person{ada}, people...) {
		programs = append(programs, begin(t, n, db, who, true), begin(t, n, db, who, false))
	}
	someone := func() int64 { return append(slices.Clone(people), ada, away)[r.IntN(6)].id }
	named := 0
	name := func() string { named++; return fmt.Sprint("channel ", named) }
	setting := func() string {
		return []string{"can_add_subscribers_group", "can_administer_channel_group", "can_subscribe_group", "can_send_message_group"}[r.IntN(4)]
	}
	allowed := func() any {
		if r.IntN(3) == 0 {
			return object{"direct_members": []int64{someone()}, "direct_subgroups": []int64{groups[r.IntN(3)]}}
		}
		all := append(ids(t, db, "SELECT group_id FROM groups WHERE name IN ('role:nobody', 'role:administrators', 'role:members')"), groups...)
		return all[r.IntN(len(all))]
	}
	folders := []int64{}
	const steps = 100
	for step := range steps {
		all := ids(t, db, "SELECT channel_id FROM channels ORDER BY channel_id")
		id := all[r.IntN(len(all))]
		current := ids(t, db, "SELECT 1 FROM channels WHERE channel_id = $1 AND private", id)
		path := fmt.Sprint("streams/", id)
		var text string
		if err := db.QueryRow(t.Context(), "SELECT name FROM channels WHERE channel_id = $1", id).Scan(&text); err != nil {
			t.Fatal(err)
		}
		switch r.IntN(25) {
		case 0:
			if len(all) < 8 {
				do("create", "POST", "channels/create", object{"name": name(), "subscribers": []int64{ada.id, someone()}, "invite_only": r.IntN(2) == 0, setting(): allowed()})
			}
		case 1, 2:
			do("join", "POST", "users/me/subscriptions", object{"subscriptions": []object{{"name": text}}, "principals": []int64{someone(), someone()}, "send_new_subscription_messages": false})
		case 3, 4:
			do("leave", "DELETE", "users/me/subscriptions", object{"subscriptions": []string{text}, "principals": []int64{someone()}, "send_messages_to_removed_subscribers": false})
		case 5:
			do("privacy", "PATCH", path, object{"is_private": len(current) == 0})
		case 6:
			do("name", "PATCH", path, object{"new_name": name(), "description": name()})
		case 7, 8:
			do("setting", "PATCH", path, object{setting(): object{"new": allowed()}})
		case 9:
			do("archive", "DELETE", path, nil)
		case 10:
			do("back", "PATCH", path, object{"is_archived": false})
		case 11:
			do("default", []string{"POST", "DELETE"}[r.IntN(2)], "default_streams", object{"stream_id": id})
		case 12:
			do("role", "PATCH", fmt.Sprint("users/", people[r.IntN(4)].id), object{"role": []int{200, 400, 400, 600}[r.IntN(4)]})
		case 13:
			if r.IntN(2) == 0 {
				do("off", "DELETE", fmt.Sprint("users/", away.id), nil)
			} else {
				do("on", "POST", fmt.Sprint("users/", away.id, "/reactivate"), nil)
			}
		case 14:
			do("member", "POST", fmt.Sprint("user_groups/", groups[r.IntN(3)], "/members"), object{[]string{"add", "delete"}[r.IntN(2)]: []int64{someone()}})
		case 15:
			if r.IntN(2) == 0 {
				do("inside", "POST", fmt.Sprint("user_groups/", groups[r.IntN(3)], "/subgroups"), object{[]string{"add", "delete"}[r.IntN(2)]: []int64{groups[r.IntN(3)]}})
			} else {
				do("own", "POST", "users/me/subscriptions/properties", object{"subscription_data": []object{{"stream_id": id, "property": []string{"is_muted", "pin_to_top"}[r.IntN(2)], "value": r.IntN(2) == 0}}})
			}
		case 16:
			switch {
			case len(folders) < 3:
				answer := do("folder", "POST", "channel_folders/create", object{"name": name(), "description": "for *tests*"})
				folders = append(folders, number(answer["channel_folder_id"]))
			case r.IntN(3) == 0:
				r.Shuffle(len(folders), func(i, j int) { folders[i], folders[j] = folders[j], folders[i] })
				do("order", "PATCH", "channel_folders", object{"order": folders})
			case r.IntN(2) == 0:
				do("folder name", "PATCH", fmt.Sprint("channel_folders/", folders[0]), object{"name": name(), "is_archived": r.IntN(2) == 0})
			default:
				do("into folder", "PATCH", path, object{"folder_id": folders[r.IntN(3)]})
			}
		}
		group := groups[r.IntN(len(groups))]
		switch r.IntN(12) {
		case 0:
			do("person", "PATCH", fmt.Sprint("users/", someone()), object{"full_name": fmt.Sprintf("Person %d", step)})
		case 1:
			do("group name", "PATCH", fmt.Sprint("user_groups/", group), object{"name": fmt.Sprint("team ", step+10), "description": name()})
		case 2:
			do("group setting", "PATCH", fmt.Sprint("user_groups/", group), object{[]string{"can_mention_group", "can_join_group", "can_manage_group"}[r.IntN(3)]: object{"new": allowed()}})
		case 3:
			do("group off", "POST", fmt.Sprint("user_groups/", group, "/deactivate"), nil)
		case 4:
			do("group on", "PATCH", fmt.Sprint("user_groups/", group), object{"deactivated": false})
		case 5:
			if len(groups) < 6 {
				answer := do("group", "POST", "user_groups/create", object{"name": fmt.Sprint("team ", step+10), "description": "", "members": []int64{someone()}, "can_mention_group": allowed()})
				if answer["group_id"] != nil {
					groups = append(groups, number(answer["group_id"]))
				}
			}
		case 6:
			// There is no operation of Zulip's for these yet.
			changes = append(changes, "a permission")
			exec(t, db, "UPDATE permissions SET can_create_groups = $1, can_add_subscribers_group = $2", group, groups[0])
		case 7:
			changes = append(changes, "who sees an address, and the address")
			exec(t, db, "UPDATE users SET email_visibility = $2, email = $3 WHERE user_id = $1", away.id, 1+r.IntN(5), fmt.Sprintf("zoe%d@example.com", step/2*2))
		case 8:
			status, answer := ada.call(t, n, "POST", "users", object{"email": fmt.Sprintf("new%d@example.com", step), "password": "correct horse battery", "full_name": "Somebody New"})
			changes = append(changes, fmt.Sprint(status, " a new person ", answer))
		case 9:
			invite(t, db, ada.id)
		}
		reader := append(slices.Clone(people), ada)[r.IntN(5)]
		by := func(what, path string, values object) {
			status, answer := reader.call(t, n, "POST", path, values)
			if changes = append(changes, fmt.Sprint(status, " ", reader.email, " ", what, " ", values)); status == 200 {
				done[what]++
			} else if what != "send" && what != "topic" {
				t.Fatal(answer, changes[len(changes)-1])
			}
		}
		theirs := ids(t, db, `SELECT DISTINCT m.message_id FROM received($1) r JOIN messages m ON m.conversation_id = r.conversation_id
			OR m.channel_id = r.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival) ORDER BY 1`, reader.id)
		some := []int64{}
		for range min(len(theirs), 4) {
			some = append(some, theirs[r.IntN(len(theirs))])
		}
		switch r.IntN(9) {
		case 0, 1, 2:
			by("send", "messages", object{"type": "stream", "to": id, "topic": fmt.Sprint("topic ", r.IntN(3)), "content": "x", "read_by_sender": r.IntN(2) == 0})
		case 3:
			by("send", "messages", object{"type": "direct", "to": []int64{someone(), someone()}, "content": "x", "read_by_sender": r.IntN(2) == 0})
		case 4:
			by("read", "messages/flags", object{"messages": some, "op": "add", "flag": "read"})
		case 5:
			by("not read", "messages/flags", object{"messages": some, "op": "remove", "flag": "read"})
		case 6:
			by("star", "messages/flags", object{"messages": some, "op": []string{"add", "remove"}[r.IntN(2)], "flag": "starred"})
		case 7:
			if r.IntN(3) == 0 {
				by("read all", "mark_all_as_read", nil)
			}
		case 8:
			by("topic", "user_topics", object{"stream_id": id, "topic": fmt.Sprint([]string{"topic ", "Topic "}[r.IntN(2)], r.IntN(3)), "visibility_policy": r.IntN(4)})
		}
		settled(t, db)
		// The two ways to ask who knows a channel agree, and nothing is left of the comparison.
		if wrong := ids(t, db, `WITH a AS (SELECT u.user_id, f.channel_id, f.subscribed FROM users u CROSS JOIN LATERAL channels_for(u.user_id) f),
				b AS (SELECT person, channel, inside FROM who_knows(ARRAY(SELECT user_id FROM users), ARRAY(SELECT channel_id FROM channels)))
			SELECT (SELECT count(*) FROM (TABLE a EXCEPT TABLE b) x) + (SELECT count(*) FROM (TABLE b EXCEPT TABLE a) y)
				+ (SELECT count(*) FROM watch) + (SELECT count(*) FROM watched_pairs) + (SELECT count(*) FROM watched_channels) + (SELECT count(*) FROM watched_people)
				+ (SELECT count(*) FROM watched_groups) + (SELECT count(*) FROM watched_members) + (SELECT count(*) FROM watched_inside) + (SELECT count(*) FROM watched_inviters)`)[0]; wrong != 0 {
			t.Fatalf("%d differences after %s", wrong, changes[len(changes)-1])
		}
		var looking sync.WaitGroup
		for i, p := range programs {
			// Some look often, and others are away for longer and longer.
			if step%(10*(1+2*(i%3))) == 9 || step == steps-1 {
				looking.Go(func() { p.same(t, n, changes) })
			}
		}
		if looking.Wait(); t.Failed() {
			return
		}
	}
	t.Log(done)
	for _, what := range []string{"create", "join", "leave", "privacy", "name", "setting", "archive", "back", "default", "role", "off", "on", "member", "own", "folder", "into folder", "person", "group name", "group setting", "group off", "group on", "send", "read", "not read", "star", "read all", "topic"} {
		if done[what] == 0 {
			t.Logf("no change of this kind worked: %s", what)
		}
	}
}
