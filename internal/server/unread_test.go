package server

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// said is a message in the plain list.
type said struct {
	id             int
	channel, topic string
	people         []string // of the conversation
}

// reader is what the plain list knows about one person: an entry for each message.
type reader struct {
	id, email       string
	c               *client
	off             bool
	in              map[string]bool // channels
	unread, starred map[int]bool
}

func inOrder(all map[int]bool) string {
	return strings.Trim(fmt.Sprint(slices.Sorted(maps.Keys(all))), "[]")
}

func listed(ids []int) string { return strings.ReplaceAll(fmt.Sprint(ids), " ", ",") }

// unreadIDs are all messages in the answer about what is unread.
func unreadIDs(r reply) string {
	all := map[int]bool{}
	for _, kind := range []string{"streams", "pms", "huddles"} {
		for _, one := range r.at("unread_msgs", kind).([]any) {
			for _, id := range one.(object)["unread_message_ids"].([]any) {
				all[int(id.(float64))] = true
			}
		}
	}
	return inOrder(all)
}

// Random reading, sending, joining and leaving, against a plain list with one entry for
// each person and message.
func TestUnreadAgainstAPlainList(t *testing.T) {
	t.Parallel()
	for _, part := range []string{"one", "two", "three"} { // at the same time
		t.Run(part, func(t *testing.T) {
			t.Parallel()
			readAtRandom(t)
		})
	}
}

func readAtRandom(t *testing.T) {
	s, ada, _, _, noamID := newPeopleSite(t)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 1))
	one := func(all []string) string { return all[random.IntN(len(all))] }
	readers := []*reader{}
	for _, who := range [][2]string{{s.mei, "mei@example.com"}, {noamID, "noam@example.com"}, {s.addUser("guest@example.com", "Guest", auth.Guest), "guest@example.com"}} {
		readers = append(readers, &reader{id: who[0], email: who[1], c: s.signIn(who[1]), in: map[string]bool{}, unread: map[int]bool{}, starred: map[int]bool{}})
	}
	channels := []string{s.newChannel(ada, "Public"), s.newChannel(ada, "Protected", "invite_only", "true", "history_public_to_subscribers", "false")}
	topics := []string{"Plan", "plan", "Lunch", ""}
	messages := []said{}
	names := []string{}
	for _, r := range readers {
		names = append(names, r.id)
	}
	some := func(from []said) (ids []int) {
		for range 1 + random.IntN(8) {
			if len(from) > 0 {
				ids = append(ids, from[random.IntN(len(from))].id)
			}
		}
		slices.Sort(ids)
		return slices.Compact(ids)
	}
	numbers := func(sql string, args ...any) (ids []int) {
		rows, err := s.db.Query(t.Context(), sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		return ids
	}
	history := []string{}
	for step := range 220 {
		r := readers[random.IntN(3)]
		channel, topic := one(channels), one(topics)
		note := func(what string, about ...any) {
			history = append(history, fmt.Sprint(step, " ", r.email, " ", what, " ", about))
		}
		what := random.IntN(20)
		if r.off && what != 19 {
			continue
		}
		readable := map[int]bool{}
		for _, id := range numbers("SELECT may_read($1, ARRAY(SELECT message_id FROM messages))", r.id) {
			readable[id] = true
		}
		known := slices.DeleteFunc(slices.Clone(messages), func(m said) bool { return !readable[m.id] })
		switch what {
		case 0, 1, 2, 3, 4, 5, 6:
			read := random.IntN(2) == 0
			values := []string{"type", "stream", "to", channel, "topic", topic, "content", "x", "read_by_sender", strconv.FormatBool(read)}
			m := said{channel: channel, topic: topic}
			if random.IntN(3) == 0 {
				people := append(slices.Clone(names[:random.IntN(4)]), r.id)
				slices.SortFunc(people, func(a, b string) int { return len(a)*1000 - len(b)*1000 + strings.Compare(a, b) })
				if people = slices.Compact(people); slices.ContainsFunc(readers, func(o *reader) bool { return o.off && slices.Contains(people, o.id) }) {
					continue
				}
				m = said{people: people}
				values = []string{"type", "direct", "to", "[" + strings.Join(people, ",") + "]", "content", "x", "read_by_sender", strconv.FormatBool(read)}
			} else if !r.in[channel] {
				continue
			}
			m.id, _ = strconv.Atoi(number(r.c.zulip(200, "POST", "/messages", form(values...)).at("id")))
			messages = append(messages, m)
			for _, o := range readers {
				if !o.off && (m.channel != "" && o.in[m.channel] || slices.Contains(m.people, o.id)) && !(o == r && read) {
					o.unread[m.id] = true
				}
			}
			note("sends", m, read)
		case 7, 8, 9, 10:
			ids := some(messages) // those that they can't read too
			r.c.zulip(200, "POST", "/messages/flags", form("messages", listed(ids), "op", "add", "flag", "read"))
			for _, id := range ids {
				delete(r.unread, id)
			}
			note("reads", ids)
		case 11, 12:
			ids := some(known)
			r.c.zulip(200, "POST", "/messages/flags", form("messages", listed(ids), "op", "remove", "flag", "read"))
			for _, m := range messages {
				if slices.Contains(ids, m.id) && (m.channel == "" || r.in[m.channel]) {
					r.unread[m.id] = true
				}
			}
			note("marks as unread", ids)
		case 13:
			ids, op := some(known), one([]string{"add", "remove"})
			r.c.zulip(200, "POST", "/messages/flags", form("messages", listed(ids), "op", op, "flag", "starred"))
			for _, id := range ids {
				if delete(r.starred, id); op == "add" {
					r.starred[id] = true
				}
			}
			note(op+" star", ids)
		case 14:
			if !r.in[channel] {
				continue
			}
			whole := random.IntN(2) == 0
			if whole {
				r.c.zulip(200, "POST", "/mark_stream_as_read", form("stream_id", channel))
			} else if s.one("SELECT EXISTS (SELECT FROM messages m WHERE channel_id = $1 AND lower(topic) = lower($2) AND EXISTS (SELECT FROM received($3) r WHERE r.channel_id = m.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival)))::text", channel, topic, r.id) == "true" {
				sent := topic
				if sent == "" {
					sent = "general chat"
				}
				r.c.zulip(200, "POST", "/mark_topic_as_read", form("stream_id", channel, "topic_name", sent))
			} else {
				continue
			}
			for _, m := range messages {
				if m.channel == channel && (whole || strings.EqualFold(m.topic, topic)) {
					delete(r.unread, m.id)
				}
			}
			note("reads all of", channel, topic, whole)
		case 15:
			if random.IntN(3) == 0 {
				equal(t, "all", r.c.zulip(200, "POST", "/mark_all_as_read", "").at("complete").(bool), true)
				clear(r.unread)
				note("reads everything")
			}
		case 16, 17:
			if !r.in[channel] {
				s.putIn(channel, r.id)
				r.in[channel] = true
				note("joins", channel)
			}
		case 18:
			if r.in[channel] {
				s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1 AND user_id = $2", channel, r.id)
				delete(r.in, channel)
				for _, m := range messages {
					if m.channel == channel {
						delete(r.unread, m.id)
					}
				}
				note("leaves", channel)
			}
		case 19:
			s.exec("UPDATE users SET active = $1 WHERE user_id = $2", r.off, r.id)
			if r.off = !r.off; !r.off {
				r.c = s.signIn(r.email)
			}
			note("is off", r.off)
		}
		if r = readers[random.IntN(3)]; r.off {
			continue
		}
		check := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Fatalf("%s of %s: %s\nwant %s\n%s\nranges: %s", what, r.email, got, want, strings.Join(history[max(0, len(history)-25):], "\n"),
					s.one("SELECT coalesce(string_agg(place || ': ' || first || '-' || last, ', ' ORDER BY place, first), '') FROM read_ranges WHERE user_id = $1", r.id))
			}
		}
		check("unread", unreadIDs(r.c.zulip(200, "POST", "/register", form("fetch_event_types", `["message","update_message_flags"]`, "event_types", "[]"))), inOrder(r.unread))
		check("is:unread", r.c.find(`[["is","unread"]]`), inOrder(r.unread))
		first := strconv.Itoa(newestMessage)
		// The list of everything has only what someone received, and not what they marked
		// from before they came.
		for _, id := range numbers("SELECT m.message_id FROM messages m WHERE EXISTS (SELECT FROM received($1) r WHERE r.conversation_id = m.conversation_id OR r.channel_id = m.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, m.arrival)) ORDER BY 1", r.id) {
			if r.unread[id] {
				first = strconv.Itoa(id)
				break
			}
		}
		check("first unread", number(r.c.zulip(200, "GET", "/messages?"+form("anchor", "first_unread", "num_before", "1", "num_after", "1"), "").at("anchor")), first)
		starred, plain := map[int]bool{}, map[int]bool{}
		for _, id := range numbers("SELECT may_read($1, ARRAY(SELECT message_id FROM messages))", r.id) {
			if r.starred[id] {
				starred[id] = true
			}
			if !r.unread[id] {
				plain[id] = true
			}
		}
		check("is:starred", r.c.find(`[["is","starred"]]`), inOrder(starred))
		both := maps.Clone(starred)
		maps.DeleteFunc(both, func(id int, _ bool) bool { return !r.unread[id] })
		check("is:unread and is:starred", r.c.find(`[["is","unread"],["is","starred"]]`), inOrder(both))
		if r.in[channels[0]] {
			maps.DeleteFunc(plain, func(id int, _ bool) bool {
				return !slices.ContainsFunc(messages, func(m said) bool { return m.id == id && m.channel == channels[0] })
			})
			check("what isn't unread", r.c.find(`[{"operator":"channel","operand":`+channels[0]+`},{"operator":"is","operand":"unread","negated":true}]`), inOrder(plain))
		}
		check("ranges that overlap", s.one(`SELECT count(*)::text FROM read_ranges a JOIN read_ranges b USING (user_id, place) WHERE a.first < b.first AND a.last >= b.first`), "0")
		check("ranges of channels without them", s.one(`SELECT count(*)::text FROM read_ranges r WHERE place % 2 = 0
			AND NOT EXISTS (SELECT FROM subscriptions s WHERE s.user_id = r.user_id AND s.channel_id = place / 2 AND s.active)`), "0")
	}
	// Each two have an unread message between them.
	for _, r := range readers {
		if !r.off {
			r.c.zulip(200, "POST", "/mark_all_as_read", "")
			most := s.one("SELECT coalesce(max(n), 0)::text FROM (SELECT count(*) AS n FROM read_ranges WHERE user_id = $1 GROUP BY place) c", r.id)
			if most > "1" {
				t.Errorf("%s has %s ranges for a place where everything is read", r.email, most)
			}
			equal(t, "unread after all", unreadIDs(r.c.zulip(200, "POST", "/register", form("fetch_event_types", `["message","update_message_flags"]`, "event_types", "[]"))), inOrder(map[int]bool{}))
		}
	}
}

// What was unread stays unread while an account is off, also if nothing came between
// marking it and turning the account off.
func TestUnreadOfAnAccountThatWasOff(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, noamID := newPeopleSite(t)
	channel := s.newChannel(ada, "Lobby")
	s.putIn(channel, s.ada)
	say := func() string {
		return number(ada.zulip(200, "POST", "/messages", form("type", "channel", "to", channel, "topic", "Plan", "content", "x")).at("id"))
	}
	old := say()
	s.putIn(channel, noamID)
	noam.zulip(200, "POST", "/messages/flags", form("messages", "["+old+"]", "op", "remove", "flag", "read"))
	s.exec("UPDATE users SET active = false WHERE user_id = $1", noamID)
	say()
	s.exec("UPDATE users SET active = true WHERE user_id = $1", noamID)
	noam = s.signIn("noam@example.com")
	later := say()
	equal(t, "unread", unreadIDs(noam.zulip(200, "POST", "/register", form("fetch_event_types", `["message","update_message_flags"]`, "event_types", "[]"))), old+" "+later)
}

// The same, but a channel closes its history meanwhile, and opens it again.
func TestUnreadOfAnAccountThatWasOffWhileAHistoryClosed(t *testing.T) {
	t.Parallel()
	s, ada, _, noam, noamID := newPeopleSite(t)
	channel := s.newChannel(ada, "Lobby")
	s.putIn(channel, s.ada)
	old := number(ada.zulip(200, "POST", "/messages", form("type", "channel", "to", channel, "topic", "Plan", "content", "x")).at("id"))
	s.putIn(channel, noamID)
	noam.zulip(200, "POST", "/messages/flags", form("messages", "["+old+"]", "op", "remove", "flag", "read"))
	s.exec("UPDATE users SET active = false WHERE user_id = $1", noamID)
	s.exec("UPDATE channels SET private = true, shared_history = false WHERE channel_id = $1", channel)
	s.exec("UPDATE users SET active = true WHERE user_id = $1", noamID)
	s.exec("UPDATE channels SET private = false, shared_history = true WHERE channel_id = $1", channel)
	noam = s.signIn("noam@example.com")
	equal(t, "unread", unreadIDs(noam.zulip(200, "POST", "/register", form("fetch_event_types", `["message","update_message_flags"]`, "event_types", "[]"))), "")
}

// Whoever leaves several channels locks them in the order of someone who reads everything.
// Otherwise each could wait for the other.
func TestLeavingLocksInOrder(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	first, second := s.newChannel(ada, "First"), s.newChannel(ada, "Second")
	s.putIn(second, s.mei) // so that the table has them the other way round
	s.putIn(first, s.mei)
	// Without indexes, the database takes them as the table has them.
	s.exec("DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET enable_indexscan = off', current_database()); EXECUTE format('ALTER DATABASE %I SET enable_bitmapscan = off', current_database()); END $$")
	s.db.Reset()
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	lock := "SELECT FROM subscriptions WHERE user_id = $1 AND channel_id = $2 FOR SHARE NOWAIT"
	if _, err := tx.Exec(t.Context(), lock, s.mei, first); err != nil {
		t.Fatal(err)
	}
	left := make(chan struct{})
	go func() {
		defer close(left)
		mei.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["First", "Second"]`))
	}()
	for end := time.Now().Add(10 * time.Second); s.one("SELECT count(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'transactionid'") == "0"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nobody waits")
		}
	}
	if _, err := tx.Exec(t.Context(), lock, s.mei, second); err != nil {
		t.Errorf("the second channel is locked before the first: %v", err)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-left
}

func TestFlags(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	lobby, secret := s.newChannel(ada, "Lobby"), s.newChannel(ada, "Secret", "invite_only", "true")
	for _, id := range []string{s.ada, s.mei, noamID} {
		s.putIn(lobby, id)
	}
	s.putIn(secret, s.ada)
	say := func(c *client, values ...string) string {
		return number(c.zulip(200, "POST", "/messages", form(append([]string{"content", "x", "read_by_sender", "true"}, values...)...)).at("id"))
	}
	flags := func(c *client, id string) string {
		return fmt.Sprint(c.zulip(200, "GET", "/messages/"+id, "").at("message", "flags"))
	}
	first := say(ada, "type", "channel", "to", lobby, "topic", "Plan")
	second := say(ada, "type", "channel", "to", lobby, "topic", "PLAN")
	hidden := say(ada, "type", "channel", "to", secret, "topic", "Plan")
	direct := say(ada, "type", "direct", "to", "["+s.mei+"]")
	group := say(ada, "type", "direct", "to", "["+s.mei+","+noamID+"]")

	equal(t, "own", flags(ada, first), "[read]")
	equal(t, "new", flags(mei, first), "[]")
	got := mei.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["message","update_message_flags"]`))
	equal(t, "topics", fmt.Sprint(got.at("unread_msgs", "streams")), fmt.Sprintf("[map[stream_id:%s topic:Plan unread_message_ids:[%s %s]]]", lobby, first, second))
	equal(t, "people", fmt.Sprint(got.at("unread_msgs", "pms")), fmt.Sprintf("[map[other_user_id:%s sender_id:%s unread_message_ids:[%s]]]", s.ada, s.ada, direct))
	equal(t, "several people", fmt.Sprint(got.at("unread_msgs", "huddles")), fmt.Sprintf("[map[unread_message_ids:[%s] user_ids_string:%s,%s,%s]]", group, s.ada, s.mei, noamID))
	equal(t, "count", fmt.Sprint(got.at("unread_msgs", "count"), got.at("unread_msgs", "old_unreads_missing"), got.at("unread_msgs", "mentions")), "4 false []")
	s.exec("UPDATE subscriptions SET muted = true WHERE user_id = $1 AND channel_id = $2", s.mei, lobby)
	equal(t, "count without a muted channel", fmt.Sprint(mei.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["message","update_message_flags"]`)).at("unread_msgs", "count")), "2")

	// Nobody learns that a message exists which they may not read.
	for _, id := range []string{hidden, "999999"} {
		for _, change := range [][2]string{{"add", "starred"}, {"remove", "read"}, {"add", "collapsed"}} {
			mei.refused("Invalid message(s)", "POST", "/messages/flags", form("messages", "["+first+","+id+"]", "op", change[0], "flag", change[1]))
		}
		equal(t, "reading it", fmt.Sprint(mei.zulip(200, "POST", "/messages/flags", form("messages", "["+id+"]", "op", "add", "flag", "read")).at("ignored_because_not_subscribed_channels")), "[]")
		mei.refused("Invalid message(s)", "GET", "/messages/"+id+"/read_receipts", "")
	}
	mei.refused("Invalid channel ID", "POST", "/mark_stream_as_read", form("stream_id", secret))
	mei.refused("Invalid channel ID", "POST", "/mark_topic_as_read", form("stream_id", secret, "topic_name", "Plan"))
	mei.refused("No such topic 'Lunch'", "POST", "/mark_topic_as_read", form("stream_id", lobby, "topic_name", "Lunch"))
	mei.refused("Invalid flag: 'red'", "POST", "/messages/flags", form("messages", "[]", "op", "add", "flag", "red"))
	mei.refused("Flag not editable: 'mentioned'", "POST", "/messages/flags", form("messages", "[]", "op", "add", "flag", "mentioned"))

	readers := func(id string) string {
		return fmt.Sprint(ada.zulip(200, "GET", "/messages/"+id+"/read_receipts", "").at("user_ids"))
	}
	equal(t, "nobody has read it", readers(first), "[]")
	mei.zulip(200, "POST", "/messages/flags", form("messages", "["+first+"]", "op", "add", "flag", "read"))
	equal(t, "who has read it", readers(first), "["+s.mei+"]")
	mei.zulip(200, "PATCH", "/settings", form("send_read_receipts", "false"))
	equal(t, "who keeps it to themselves", readers(first), "[]")
	mei.zulip(200, "PATCH", "/settings", form("send_read_receipts", "true"))
	// Hiding someone marks their messages as read, which would tell them.
	for _, pair := range [][2]string{{s.mei, s.ada}, {s.ada, s.mei}} {
		s.exec("INSERT INTO user_mutes (user_id, muted) VALUES ($1::bigint, $2::bigint)", pair[0], pair[1])
		equal(t, "who hides the other", readers(first), "[]")
		s.exec("DELETE FROM user_mutes")
	}
	equal(t, "and shows them again", readers(first), "["+s.mei+"]")
	late := s.signInNew("late@example.com")
	s.putIn(lobby, s.one("SELECT user_id::text FROM users WHERE email = 'late@example.com'"))
	equal(t, "someone who came later hasn't", readers(first), "["+s.mei+"]")
	equal(t, "from before", flags(late, first), "[read historical]")
	late.zulip(200, "POST", "/messages/flags", form("messages", "["+first+"]", "op", "remove", "flag", "read"))
	equal(t, "from before, as unread", late.find(`[["is","unread"]]`), first)

	narrow := noam.zulip(200, "POST", "/messages/flags/narrow", form("anchor", "oldest", "num_before", "0", "num_after", "10", "narrow", `[["channel","Lobby"]]`, "op", "add", "flag", "read"))
	equal(t, "a filter", fmt.Sprint(narrow.at("processed_count"), narrow.at("updated_count"), narrow.at("first_processed_id"), narrow.at("last_processed_id"), narrow.at("found_oldest"), narrow.at("found_newest")),
		fmt.Sprint("2 2 ", first, " ", second, " true true"))
	equal(t, "what is left", noam.find(`[["is","unread"]]`), group)
	equal(t, "in a channel", noam.find(`[["is","unread"],["channel","Lobby"]]`), "")
	equal(t, "in conversations", noam.find(`[["is","unread"],["is","dm"]]`), group)
	noam.zulip(200, "POST", "/messages/flags", form("messages", "["+group+"]", "op", "add", "flag", "collapsed"))
	noam.zulip(200, "POST", "/messages/flags", form("messages", "["+group+"]", "op", "add", "flag", "starred"))
	equal(t, "several flags", flags(noam, group), "[starred collapsed]")

	// Someone who loses a message loses its star too.
	s.putIn(secret, noamID)
	kept := say(ada, "type", "channel", "to", secret, "topic", "Plan")
	noam.zulip(200, "POST", "/messages/flags", form("messages", "["+kept+"]", "op", "add", "flag", "starred"))
	stars := func() string {
		return strings.Join(noam.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["starred_messages"]`)).list("starred_messages"), " ")
	}
	equal(t, "stars", stars(), group+" "+kept)
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1 AND user_id = $2", secret, noamID)
	equal(t, "stars after leaving", stars(), group)
}

// list is a list of numbers.
func (r reply) list(path ...any) (all []string) {
	r.t.Helper()
	for _, one := range r.at(path...).([]any) {
		all = append(all, number(one))
	}
	return all
}

// Two devices, sending and leaving at the same moment never block each other for good,
// and leave nothing wrong behind.
func TestReadingAtTheSameTime(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	lobby := s.newChannel(ada, "Lobby")
	s.putIn(lobby, s.mei)
	done := make(chan error, 4)
	repeat := func(what func(i int) (int, error)) {
		go func() {
			var bad error
			for i := range 40 {
				if status, err := what(i); err != nil || status >= 500 {
					bad = fmt.Errorf("%d %v", status, err)
				}
			}
			done <- bad
		}()
	}
	post := func(c *client, path string, values ...string) (int, error) {
		return c.send("POST", path, form(values...))
	}
	for _, c := range []*client{mei, s.signIn("mei@example.com")} {
		repeat(func(i int) (int, error) {
			return post(c, "/json/messages/flags", "messages", listed([]int{i + 1, i + 2, i + 3}), "op", []string{"add", "add", "remove"}[i%3], "flag", "read")
		})
	}
	repeat(func(int) (int, error) {
		return post(mei, "/json/messages", "type", "channel", "to", lobby, "topic", "x", "content", "x", "read_by_sender", "true")
	})
	repeat(func(i int) (int, error) {
		_, err := s.db.Exec(t.Context(), "UPDATE subscriptions SET active = $1 WHERE channel_id = $2 AND user_id = $3", i%2 == 1, lobby, s.mei)
		return 200, err
	})
	for range 4 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	equal(t, "overlaps", s.one(`SELECT count(*)::text FROM read_ranges a JOIN read_ranges b USING (user_id, place) WHERE a.first < b.first AND a.last >= b.first`), "0")
	mei.zulip(200, "POST", "/mark_all_as_read", "")
	equal(t, "unread", mei.find(`[["is","unread"]]`), "")
}
