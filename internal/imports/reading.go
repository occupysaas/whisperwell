package imports

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// someone is what one person has of one place, as the messages go by.
type someone struct {
	// The run of messages without a gap that they got: from the first, up to the last.
	first, last int64
	lastPlace   int // of the last, counting the messages of the place from 1
	got         int64
	// The last one that is unread, and its place.
	unread      int64
	unreadPlace int
}

// spot is a channel or conversation.
type spot struct {
	place
	count  int // of its messages so far
	people map[int64]*someone
	inside map[int64]bool // who is in it now
	closed bool           // a private channel, where everyone reads only what they have notes for
	away   []*absent
}

// absent is a person for whom Zulip stopped keeping notes, as they were away for weeks. It
// adds them when the person comes back, by the log of joining and leaving. We do the same.
type absent struct {
	id, since int64
	log       []joined
}

type joined struct {
	after int64 // the newest message at that time
	in    bool
}

// inside says whether they were in the channel when a message came.
func (a *absent) inside(message int64) bool {
	in := len(a.log) > 0 && !a.log[0].in // who leaves first was there before the log began
	for _, j := range a.log {
		if j.after >= message {
			break
		}
		in = j.in
	}
	return in
}

// reading makes what someone may read, and what they have read, from Zulip's notes, which
// it has for each person and message. It goes through all files of messages once more.
func (i *Import) reading(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, "SELECT channel_id FROM channels WHERE private AND NOT shared_history")
	if err != nil {
		return err
	}
	closed, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	spots := map[int64]*spot{}
	for recipient, at := range i.places {
		s := &spot{place: at, people: map[int64]*someone{}, inside: map[int64]bool{}, closed: at.channel && slices.Contains(closed, at.id)}
		for _, p := range i.inside[recipient] {
			s.inside[p] = true
			s.people[p] = &someone{}
		}
		spots[recipient] = s
	}
	if err := i.absent(spots); err != nil {
		return err
	}
	times := into("channel_times", "user_id channel_id after until")
	ranges := into("read_ranges", "user_id place first last")
	unread, newest := int64(0), int64(0)
	for _, file := range i.x.messages {
		notes := map[int64][]note{}
		type message struct{ id, recipient int64 }
		var order []message
		err := i.x.each(file, map[string]func(row) error{
			"zerver_message": func(r row) error {
				order = append(order, message{r.id("id"), r.id("recipient")})
				return nil
			},
			"zerver_usermessage": func(r row) error {
				n := readNote(r)
				notes[n.message] = append(notes[n.message], n)
				return nil
			},
		})
		if err != nil {
			return err
		}
		for _, m := range order {
			if m.id <= newest {
				return fmt.Errorf("%s.json: message %d doesn't come after the one before", file, m.id)
			}
			newest = m.id
			s := spots[m.recipient]
			s.count++
			got := map[int64]bool{}
			for _, n := range notes[m.id] {
				got[n.person] = true
				// Someone who noted something about an old message didn't get it, but where only
				// notes count, Zulip lets them read it.
				if n.flags&historical == 0 || s.closed {
					s.get(n.person, m.id, times)
				}
				if n.flags&seen == 0 && s.inside[n.person] {
					s.miss(n.person, m.id, ranges)
					unread++
				}
			}
			for _, a := range s.away {
				if m.id > a.since && !got[a.id] && a.inside(m.id) {
					s.get(a.id, m.id, times)
					if s.inside[a.id] {
						s.miss(a.id, m.id, ranges)
						unread++
					}
				}
			}
			delete(notes, m.id)
		}
		if len(notes) > 0 {
			return fmt.Errorf("%s.json: zerver_usermessage has notes about messages that aren't in it", file)
		}
		if err := saveAll(ctx, tx, ranges); err != nil {
			return err
		}
	}
	// got is how many messages of a private channel with a closed history each may read.
	got := into("got", "user_id channel_id messages")
	for _, s := range spots {
		for id, p := range s.people {
			if s.channel {
				s.leave(id, p, newest, i.people[id] != nil && i.people[id].active, times)
				got.add(id, s.id, p.got)
			}
			if !s.inside[id] || newest == 0 {
				continue
			}
			if p.unread == 0 {
				ranges.add(id, s.number(), 0, newest)
			} else if s.count > p.unreadPlace {
				ranges.add(id, s.number(), p.unread+1, newest)
			}
		}
	}
	if _, err := tx.Exec(ctx, "CREATE TEMPORARY TABLE got (user_id bigint, channel_id bigint, messages bigint) ON COMMIT DROP"); err != nil {
		return err
	}
	err = quietly(ctx, tx, []string{"channel_times"}, func() error { return saveAll(ctx, tx, times, ranges, got) })
	if err != nil {
		return err
	}
	// The most important check of all.
	var wrong int64
	err = tx.QueryRow(ctx, `SELECT count(*) FROM got JOIN channels c USING (channel_id) WHERE c.private AND NOT c.shared_history AND got.messages <>
		(SELECT count(*) FROM channel_times t JOIN messages m ON m.channel_id = t.channel_id AND m.arrival > t.after AND m.arrival <= coalesce(t.until, m.arrival)
			WHERE t.user_id = got.user_id AND t.channel_id = got.channel_id)`).Scan(&wrong)
	if err != nil {
		return err
	}
	if wrong > 0 {
		return fmt.Errorf("%d people could read more or less of a private channel than in Zulip. Please report this", wrong)
	}
	i.state.Saved["unread messages of all people"] = unread
	_, err = tx.Exec(ctx, "SELECT setval('message_numbers', greatest($1, 1), $1 > 0)", newest)
	if err != nil {
		return err
	}
	for _, sql := range []string{
		"INSERT INTO accounts_off SELECT user_id, newest_number() FROM users WHERE NOT active",
		// Where they were written, as for messages that are moved here.
		`INSERT INTO channel_days SELECT coalesce((SELECT h.channel_id FROM message_history h WHERE h.message_id = m.message_id AND h.new_channel IS NOT NULL ORDER BY h.revision LIMIT 1), m.channel_id),
			(m.sent_at AT TIME ZONE 'UTC')::date, count(*) FROM messages m WHERE m.channel_id IS NOT NULL GROUP BY 1, 2`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return private(err)
		}
	}
	return nil
}

// number is what read_ranges call it.
func (s *spot) number() int64 {
	if s.channel {
		return s.id * 2
	}
	return s.id*2 + 1
}

// get notes that someone got a message, the newest so far.
func (s *spot) get(id, message int64, times *table) {
	p := s.people[id]
	if p == nil {
		p = &someone{}
		s.people[id] = p
	}
	p.got++
	if p.first == 0 || p.lastPlace != s.count-1 {
		if p.first != 0 && s.channel {
			times.add(id, s.id, p.first-1, p.last)
		}
		p.first = message
	}
	p.last, p.lastPlace = message, s.count
}

// miss notes that it's unread. What is between it and the unread one before is read.
func (s *spot) miss(id, message int64, ranges *table) {
	p := s.people[id]
	if p.unread == 0 || s.count > p.unreadPlace+1 {
		first := p.unread + 1
		if p.unread == 0 {
			first = 0
		}
		ranges.add(id, s.number(), first, message-1)
	}
	p.unread, p.unreadPlace = message, s.count
}

// leave ends someone's last run, unless they are still there and it has the newest message.
func (s *spot) leave(id int64, p *someone, newest int64, active bool, times *table) {
	there := s.inside[id] && active
	if p.first != 0 {
		if there && p.lastPlace == s.count {
			times.add(id, s.id, p.first-1, nil)
			return
		}
		times.add(id, s.id, p.first-1, p.last)
	}
	if there {
		after := newest
		if s.count == 0 {
			after = 0
		}
		times.add(id, s.id, after, nil)
	}
}

func (i *Import) absent(spots map[int64]*spot) error {
	channels := map[int64]*spot{}
	for _, s := range spots {
		if s.channel {
			channels[s.id] = s
		}
	}
	type key struct{ person, channel int64 }
	all := map[key]*absent{}
	type entry struct {
		joined
		id int64
	}
	logs := map[key][]entry{}
	err := i.x.each("realm", map[string]func(row) error{"zerver_realmauditlog": func(r row) error {
		kind := r.id("event_type")
		if kind != 301 && kind != 302 && kind != 303 { // came for the first time, came back, left
			return nil
		}
		person := i.people[r.id("modified_user")]
		if person == nil || person.away == nil {
			return nil
		}
		k := key{person.id, r.id("modified_stream")}
		if all[k] == nil && channels[k.channel] != nil {
			all[k] = &absent{id: person.id, since: *person.away}
			channels[k.channel].away = append(channels[k.channel].away, all[k])
		}
		logs[k] = append(logs[k], entry{joined{r.id("event_last_message_id"), kind != 303}, r.id("id")})
		return nil
	}})
	if err != nil {
		return err
	}
	for k, a := range all {
		log := logs[k]
		slices.SortFunc(log, func(a, b entry) int {
			if a.after != b.after {
				return int(a.after - b.after)
			}
			return int(a.id - b.id)
		})
		for _, e := range log {
			a.log = append(a.log, e.joined)
		}
	}
	return nil
}

// finish goes on where Zulip's numbers end, and counts what is in the database.
func (i *Import) finish(ctx context.Context, tx pgx.Tx) error {
	for table, column := range map[string]string{"users": "user_id", "groups": "group_id", "channels": "channel_id", "channel_folders": "folder_id",
		"conversations": "conversation_id", "linkifiers": "id", "profile_fields": "id", "realm_emoji": "emoji_id"} {
		_, err := tx.Exec(ctx, fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', '%s'), max(%s)) FROM %s HAVING count(*) > 0", table, column, column, table))
		if err != nil {
			return err
		}
	}
	// Without this, the database expects these tables to be empty, and counts slowly.
	if _, err := tx.Exec(ctx, "ANALYZE"); err != nil {
		return err
	}
	wrong := 0
	for what, sql := range counts {
		var n int64
		if err := tx.QueryRow(ctx, sql).Scan(&n); err != nil {
			return err
		}
		if n != i.state.Saved[what] {
			i.say("  %s: %d in the export, %d in the database", what, i.state.Saved[what], n)
			wrong++
		}
	}
	if wrong > 0 {
		return errors.New("not everything is in the database. Please report this")
	}
	return nil
}

// unreadCount doesn't look at each message for each person: that would be billions for a
// large organization. It counts the messages up to each end of a range, once for everyone.
const unreadCount = `WITH inside AS (SELECT user_id, channel_id * 2 AS place FROM subscriptions WHERE active
		UNION ALL SELECT user_id, conversation_id * 2 + 1 FROM conversation_people),
	spots AS (SELECT coalesce(channel_id * 2, conversation_id * 2 + 1) AS place, message_id AS at FROM messages),
	ends AS (SELECT place, first - 1 AS at FROM read_ranges UNION SELECT place, last FROM read_ranges),
	upto AS MATERIALIZED (SELECT place, at, sum(message) OVER (PARTITION BY place ORDER BY at, message DESC ROWS UNBOUNDED PRECEDING) AS n, message = 0 AS is_end
		FROM (SELECT place, at, 1 AS message FROM spots UNION ALL SELECT place, at, 0 FROM ends) x)
	SELECT ((SELECT coalesce(sum(n), 0) FROM inside JOIN (SELECT place, count(*) AS n FROM spots GROUP BY 1) s USING (place))
		- (SELECT coalesce(sum(l.n - f.n), 0) FROM inside JOIN read_ranges r USING (user_id, place)
			JOIN upto f ON f.is_end AND f.place = r.place AND f.at = r.first - 1 JOIN upto l ON l.is_end AND l.place = r.place AND l.at = r.last))::bigint`

// counts ask the database for what the steps counted in the export.
var counts = map[string]string{
	"people and bots":                      "SELECT count(*) FROM users WHERE server_bot IS NULL AND NOT (NOT active AND email ~ '^bot-[0-9]+@whisperwell[.]invalid$')",
	"groups with a name":                   "SELECT count(*) FROM groups WHERE name IS NOT NULL AND NOT system",
	"people in groups":                     "SELECT count(*) FROM group_members JOIN groups USING (group_id) WHERE NOT system",
	"channels":                             "SELECT count(*) FROM channels",
	"people in channels, or who left them": "SELECT count(*) FROM subscriptions",
	"conversations":                        "SELECT count(*) FROM conversations",
	"linkifiers":                           "SELECT count(*) FROM linkifiers",
	"emoji":                                "SELECT count(*) FROM realm_emoji",
	"pictures of people":                   "SELECT count(*) FROM user_pictures",
	"files":                                "SELECT count(*) FROM files WHERE created_at IS NOT NULL",
	"messages":                             "SELECT count(*) FROM messages",
	"changes to messages":                  "SELECT count(*) FROM message_history",
	"starred messages":                     "SELECT count(*) FROM message_flags WHERE 'starred' = ANY(flags)",
	"reactions":                            "SELECT count(*) FROM reactions",
	"polls":                                "SELECT count(*) FROM submessages WHERE kind = 'poll'",
	"unread messages of all people":        unreadCount,
}
