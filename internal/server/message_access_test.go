package server

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
)

// post puts a message in a channel, as M2 will.
func (s *site) post(channel string) string {
	s.t.Helper()
	return s.one("INSERT INTO messages (channel_id, sender_id) VALUES ($1, $2) RETURNING message_id::text", channel, s.ada)
}

// reads names those of the messages that a person may read.
func (s *site) reads(person string, messages ...string) string {
	s.t.Helper()
	ids := []int64{}
	for _, m := range messages {
		id, _ := strconv.ParseInt(m, 10, 64)
		ids = append(ids, id)
	}
	who, _ := strconv.ParseInt(person, 10, 64)
	found, err := access.Readable(s.t.Context(), s.db, who, ids)
	if err != nil {
		s.t.Fatal(err)
	}
	out := ""
	for i, id := range ids {
		if slices.Contains(found, id) {
			out += fmt.Sprint(i + 1)
		}
	}
	return out
}

func (s *site) audience(message string) string {
	s.t.Helper()
	return s.one("SELECT coalesce(string_agg(id::text, ' ' ORDER BY id), '') FROM audience($1) AS id", message)
}

// told says whether someone gets events about a message.
func (s *site) told(person, message string) bool {
	s.t.Helper()
	return slices.Contains(strings.Fields(s.audience(message)), person)
}

// Everyone against every kind of channel, with a message from before they were
// there, one while they were, one while they were away, and one after they came back.
func TestWhoReadsMessages(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	guestID := s.addUser("guest@example.com", "Guest", auth.Guest)
	adminID := s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	public := s.newChannel(ada, "Public")
	shared := s.newChannel(ada, "Shared", "invite_only", "true", "history_public_to_subscribers", "true")
	protected := s.newChannel(ada, "Protected", "invite_only", "true", "history_public_to_subscribers", "false")
	for _, c := range []struct{ id, name, member, admin, guest string }{
		{public, "Public", "1234", "1234", "1234"}, {shared, "Shared", "1234", "", "1234"}, {protected, "Protected", "24", "", "24"},
	} {
		join := func() { s.putIn(c.id, s.mei, guestID) }
		leave := func() {
			ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted(c.name), "principals", "["+s.mei+","+guestID+"]"))
		}
		first := s.post(c.id)
		equal(t, c.name+": nobody in it yet", s.reads(guestID, first), "")
		join()
		second := s.post(c.id)
		equal(t, c.name+": told of the second", s.told(s.mei, second) && s.told(guestID, second), true)
		equal(t, c.name+": told of a change of the first", s.told(s.mei, first), c.id != protected)
		leave()
		third := s.post(c.id)
		all := []string{first, second, third}
		away := ""
		if c.id == public {
			away = "123"
		}
		equal(t, c.name+": member away", s.reads(s.mei, all...), away)
		equal(t, c.name+": guest away", s.reads(guestID, all...), "")
		join()
		all = append(all, s.post(c.id))
		equal(t, c.name+": member", s.reads(s.mei, all...), c.member)
		equal(t, c.name+": guest", s.reads(guestID, all...), c.guest)
		equal(t, c.name+": administrator who isn't in it", s.reads(adminID, all...), c.admin)
		equal(t, c.name+": other member", s.reads(noamID, all...), c.admin)
		ada.zulip(200, "DELETE", "/streams/"+c.id, "")
		equal(t, c.name+": archived", s.reads(s.mei, all...), c.member)
	}

	// Someone who may join without being there reads what they received, and nothing else.
	id := s.newChannel(ada, "Open to Mei", "invite_only", "true", "history_public_to_subscribers", "false", "can_subscribe_group", onlyPerson(s.mei))
	before := s.post(id)
	s.putIn(id, s.mei)
	during := s.post(id)
	mei.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Open to Mei")))
	after := s.post(id)
	equal(t, "left but may join", s.reads(s.mei, before, during, after), "2")
	equal(t, "gets no events", s.told(s.mei, during), false)
	s.exec("UPDATE channels SET can_subscribe_group = system_group('role:nobody') WHERE channel_id = $1", id)
	equal(t, "may not join any more", s.reads(s.mei, before, during, after), "")
}

func TestWhoReadsConversations(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	between := s.one("SELECT conversation_of(ARRAY[$1, $2, $1]::bigint[])::text", s.mei, noamID)
	equal(t, "the same people", s.one("SELECT conversation_of(ARRAY[$1, $2]::bigint[])::text", noamID, s.mei), between)
	alone := s.one("SELECT conversation_of(ARRAY[$1]::bigint[])::text", s.mei)
	equal(t, "another one", alone != between, true)
	write := func(id string) string {
		return s.one("INSERT INTO messages (conversation_id, sender_id) VALUES ($1, $2) RETURNING message_id::text", id, s.mei)
	}
	first, own := write(between), write(alone)
	equal(t, "one of them", s.reads(s.mei, first, own), "12")
	equal(t, "the other", s.reads(noamID, first, own), "1")
	equal(t, "the owner", s.reads(s.ada, first, own), "")
	equal(t, "who is told", s.audience(first), s.one("SELECT string_agg(id::text, ' ' ORDER BY id) FROM unnest(ARRAY[$1, $2]::bigint[]) id", s.mei, noamID))
	ada.zulip(200, "DELETE", "/users/"+noamID, "")
	equal(t, "turned off", s.reads(noamID, first), "")
	equal(t, "only the other is told", s.audience(first), s.mei)
	second := write(between)
	ada.zulip(200, "POST", "/users/"+noamID+"/reactivate", "")
	equal(t, "back again", s.reads(noamID, first, second), "12")
	if _, err := s.db.Exec(t.Context(), "UPDATE messages SET conversation_id = $2 WHERE message_id = $1", first, alone); err == nil {
		t.Error("a message moved to another conversation")
	}
}

// Random histories, against a plain list of who was where when each message came.
func TestMessagesFollowHistory(t *testing.T) {
	t.Parallel()
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 1))
	s := newSite(t)
	people := []string{s.ada, s.mei, s.addUser("noam@example.com", "Noam", auth.Member), s.addUser("guest@example.com", "Guest", auth.Guest), s.addUser("ines@example.com", "Ines", auth.Administrator)}
	guest := people[3]
	ada := s.signIn("ada@example.com")
	channels := []string{s.newChannel(ada, "A"), s.newChannel(ada, "B"), s.newChannel(ada, "C")}
	s.exec("UPDATE subscriptions SET active = false")

	type message struct {
		id, channel string
		here        map[string]bool // who was there when it came
	}
	var messages []*message
	in, off := map[[2]string]bool{}, map[string]bool{}
	private, protected := map[string]bool{}, map[string]bool{}
	here := func(channel string) map[string]bool {
		out := map[string]bool{}
		for _, p := range people {
			out[p] = in[[2]string{p, channel}] && !off[p]
		}
		return out
	}
	check := func(what string) {
		t.Helper()
		var ids []string
		for _, m := range messages {
			ids = append(ids, m.id)
		}
		for _, p := range people {
			who, _ := strconv.ParseInt(p, 10, 64)
			rows, err := s.db.Query(t.Context(), "SELECT may_read($1, $2::bigint[])::text", who, ids)
			if err != nil {
				t.Fatal(err)
			}
			found, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			for i, m := range messages {
				is := in[[2]string{p, m.channel}]
				want := !off[p] && (is || !private[m.channel] && p != guest) && (!protected[m.channel] || m.here[p])
				if slices.Contains(found, m.id) != want {
					t.Fatalf("after %s: person %s, message %d in %s: want %v", what, p, i, m.channel, want)
				}
				told := s.told(p, m.id)
				if told != (want && is) {
					t.Fatalf("after %s: person %s is told of message %d: %v", what, p, i, told)
				}
			}
		}
	}
	for step := range 250 {
		p, c := people[random.IntN(len(people))], channels[random.IntN(len(channels))]
		what := ""
		switch random.IntN(10) {
		case 0, 1, 2:
			what = "a message in " + c
			messages = append(messages, &message{id: s.post(c), channel: c, here: here(c)})
		case 3, 4:
			what = p + " joining " + c
			s.exec("SELECT join_channels(ARRAY[$1]::bigint[], ARRAY[$2]::bigint[], NULL)", p, c)
			in[[2]string{p, c}] = true
		case 5, 6:
			what = p + " leaving " + c
			s.exec("UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id = $2", p, c)
			in[[2]string{p, c}] = false
		case 7:
			if len(messages) == 0 {
				continue
			}
			m := messages[random.IntN(len(messages))]
			if m.channel == c {
				continue
			}
			what = "moving " + m.id + " to " + c
			s.exec("UPDATE messages SET channel_id = $2 WHERE message_id = $1", m.id, c)
			m.channel, m.here = c, here(c)
		case 8:
			if p == s.ada {
				continue
			}
			what = "turning " + p + " off or on"
			off[p] = !off[p]
			s.exec("UPDATE users SET active = $2 WHERE user_id = $1", p, !off[p])
		case 9:
			private[c] = random.IntN(3) > 0
			protected[c] = private[c] && random.IntN(3) > 0
			what = fmt.Sprint(c, " private ", private[c], " protected ", protected[c])
			s.exec("UPDATE channels SET private = $2, shared_history = $3 WHERE channel_id = $1", c, private[c], !protected[c])
		}
		if step%5 == 0 || step > 240 {
			check(what)
		}
	}
	check("everything")
	equal(t, "messages without a change of channel keep their arrival", s.count("SELECT count(*) FROM messages WHERE arrival < message_id"), 0)
	s.exec("UPDATE messages SET arrival = 1, sent_at = now()")
	check("an update that isn't a move")
}

// A message that is still being saved when someone joins or leaves is on the side
// where it was first, and one that starts then waits.
func TestMessagesAndJoiningInOrder(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	id := s.newChannel(ada, "Protected", "invite_only", "true", "history_public_to_subscribers", "false")
	// begin starts something in a transaction, and says when it's done waiting.
	begin := func(sql string, args ...any) (pgx.Tx, chan string) {
		tx, err := s.db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		done := make(chan string, 1)
		go func() {
			var out string
			if err := tx.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
				out = err.Error()
			}
			done <- out
		}()
		return tx, done
	}
	waits := func(done chan string) {
		t.Helper()
		select {
		case got := <-done:
			t.Fatalf("it didn't wait: %s", got)
		case <-time.After(200 * time.Millisecond):
		}
	}
	const send = "INSERT INTO messages (channel_id, sender_id) VALUES ($1, $2) RETURNING message_id::text"
	const join = "WITH j AS (INSERT INTO subscriptions (user_id, channel_id, color) VALUES ($1, $2, '#76ce90') ON CONFLICT (user_id, channel_id) DO UPDATE SET active = true RETURNING 1) SELECT count(*)::text FROM j"
	const leave = "WITH l AS (UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id = $2 RETURNING 1) SELECT count(*)::text FROM l"
	commit := func(tx pgx.Tx) {
		t.Helper()
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, one := range []struct {
		change              string
		sentFirst, sentLast string // whether she reads it
	}{{join, "", "1"}, {leave, "1", ""}} {
		sending, sent := begin(send, id, s.ada)
		first := <-sent
		second, another := begin(send, id, s.ada)
		<-another // sending doesn't wait for sending
		commit(second)
		changing, changed := begin(one.change, s.mei, id)
		waits(changed)
		commit(sending)
		<-changed
		late, sentLate := begin(send, id, s.ada)
		waits(sentLate)
		commit(changing)
		last := <-sentLate
		commit(late)
		if one.change == leave {
			s.exec("SELECT join_channels(ARRAY[$1]::bigint[], ARRAY[$2]::bigint[], NULL)", s.mei, id)
		}
		equal(t, "sent before", s.reads(s.mei, first), one.sentFirst)
		equal(t, "sent after", s.reads(s.mei, last), one.sentLast)
	}
}

// Someone and their bot are turned off and on, and others join and leave two channels
// at once, while messages move in both directions.
func TestMovingWhilePeopleChange(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	hidden := []string{"invite_only", "true", "history_public_to_subscribers", "false"}
	a, b := s.newChannel(ada, "A", hidden...), s.newChannel(ada, "B", hidden...)
	bot := s.addUser("bot@example.com", "Bot", auth.Member)
	noam := s.addUser("noam@example.com", "Noam", auth.Member)
	s.exec("UPDATE users SET bot_type = 1, bot_owner_id = $2 WHERE user_id = $1", bot, s.mei)
	s.putIn(b, s.mei)
	s.putIn(a, bot)
	first, second := s.post(a), s.post(b)
	done := make(chan error, 4)
	run := func(sql string, args func(n int) []any) {
		for n := range 100 {
			if _, err := s.db.Exec(context.Background(), sql, args(n)...); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}
	to := func(n int, x, y string) string { return []string{x, y}[n%2] }
	go run("UPDATE messages SET channel_id = $2 WHERE message_id = $1", func(n int) []any { return []any{first, to(n, b, a)} })
	go run("UPDATE messages SET channel_id = $2 WHERE message_id = $1", func(n int) []any { return []any{second, to(n, a, b)} })
	go func() {
		for range 20 {
			for _, step := range [][2]string{{"DELETE", "/json/users/" + s.mei}, {"POST", "/json/users/" + s.mei + "/reactivate"}} {
				if status, err := ada.send(step[0], step[1], ""); err != nil || status != 200 {
					done <- fmt.Errorf("%s %s = %d %w", step[0], step[1], status, err)
					return
				}
			}
			if _, err := s.db.Exec(context.Background(), "UPDATE users SET active = true WHERE user_id = $1", bot); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	// Back in the later channel and new in the earlier one, by one call. Like all who
	// change that, it holds the lock on the administration.
	go func() {
		for n := range 90 {
			step := []string{
				"SELECT join_channels(ARRAY[$1]::bigint[], ARRAY[$2, $3]::bigint[], NULL)",
				"DELETE FROM subscriptions WHERE user_id = $1 AND channel_id = $2 AND $3 <> 0",
				"UPDATE subscriptions SET active = false WHERE user_id = $1 AND channel_id IN ($2, $3)",
			}[n%3]
			if err := pgx.BeginFunc(context.Background(), s.db, func(tx pgx.Tx) error {
				if _, err := tx.Exec(context.Background(), "SELECT pg_advisory_xact_lock(hashtext('account administration'))"); err != nil {
					return err
				}
				_, err := tx.Exec(context.Background(), step, noam, a, b)
				return err
			}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 4 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	equal(t, "times that disagree", s.count(`SELECT count(*) FROM (SELECT user_id, channel_id FROM subscriptions JOIN users u USING (user_id) WHERE subscriptions.active AND u.active) s
		FULL JOIN (SELECT user_id, channel_id FROM channel_times WHERE until IS NULL) t USING (user_id, channel_id) WHERE s IS NULL OR t IS NULL`), 0)

	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	missed, alsoMissed := s.post(a), s.post(b)
	ada.zulip(200, "POST", "/users/"+s.mei+"/reactivate", "")
	s.exec("UPDATE users SET active = true WHERE user_id = $1", bot)
	equal(t, "the person while turned off", s.reads(s.mei, alsoMissed, s.post(b)), "2")
	equal(t, "their bot", s.reads(bot, missed, s.post(a)), "2")
}

// What would let someone read more isn't possible, whatever the code does.
func TestMessageAccessIsKept(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	id := s.newChannel(ada, "Protected", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(id, s.mei)
	s.exec("DELETE FROM subscriptions WHERE user_id = $1 AND channel_id = $2", s.mei, id)
	missed := s.post(id)
	s.putIn(id, s.mei)
	equal(t, "after a deleted row", s.reads(s.mei, missed), "")
	between := s.one("SELECT conversation_of(ARRAY[$1, $2]::bigint[])::text", s.mei, s.ada)
	for _, wrong := range []string{
		"UPDATE subscriptions SET user_id = " + noamID + " WHERE channel_id = " + id,
		"INSERT INTO conversation_people (user_id, conversation_id) VALUES (" + noamID + ", " + between + ")",
		"DELETE FROM conversation_people WHERE user_id = " + s.mei,
		"UPDATE conversation_people SET user_id = " + noamID + " WHERE user_id = " + s.mei,
		"TRUNCATE subscriptions",
		"TRUNCATE conversations CASCADE",
		"UPDATE conversations SET people = ARRAY[" + noamID + "]",
	} {
		if _, err := s.db.Exec(t.Context(), wrong); err == nil {
			t.Errorf("this worked: %s", wrong)
		}
	}
	err := pgx.BeginTxFunc(t.Context(), s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "UPDATE users SET active = false WHERE user_id = $1", s.mei)
		return err
	})
	if err == nil {
		t.Error("an account was turned off with an old view of who is where")
	}
}
