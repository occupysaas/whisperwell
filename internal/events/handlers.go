// Adapted from Zulip: zerver/tornado/views.py, zerver/tornado/event_queue.py,
// zerver/views/events_register.py and zerver/lib/events.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Queues are in the database, and the state
// that a program gets is the one at the place where its queue begins.

package events

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	usualLife  = 10 * time.Minute
	mobileLife = 12 * time.Hour
	longest    = 7 * 24 * time.Hour

	// steps are the numbers that programs see for each place in the log. The first
	// ones are for events, and those from beats on for heartbeats. JavaScript counts
	// exactly up to 2^53, which is enough for 137 billion events.
	steps = 1 << 16
	beats = 1 << 8

	// Limits for one person. Each program needs one queue.
	mostQueues  = 200
	mostOptions = 10_000 // bytes
)

// Events adds Zulip's operations for events.
func (s *Service) Events(a *zulipapi.API) {
	s.init()
	a.Handle("register-queue", s.register)
	a.Handle("get-events", s.get)
	a.Handle("delete-queue", s.remove)
}

// newName is a name that nobody can guess, in the form that Zulip has: a UUID.
func newName() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // it never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// savable is text that PostgreSQL can compare. No name has what is left out.
func savable(text string) string { return strings.ReplaceAll(text, "\x00", "\uFFFF") }

func badQueue(name string) error {
	return &zulipapi.Error{Code: "BAD_EVENT_QUEUE_ID", Message: "Bad event queue ID: " + name, Data: map[string]any{"queue_id": name}}
}

// lifetime is a number of seconds, or "mobile".
type lifetime time.Duration

func (l *lifetime) UnmarshalJSON(data []byte) error {
	var word string
	if json.Unmarshal(data, &word) == nil && word == "mobile" {
		*l = lifetime(mobileLife)
		return nil
	}
	var seconds int64
	if string(data) == "null" || json.Unmarshal(data, &seconds) != nil || seconds <= 0 {
		return zulipapi.Fail("Invalid idle_queue_timeout")
	}
	*l = lifetime(min(seconds, int64(longest/time.Second)) * int64(time.Second))
	return nil
}

func (s *Service) register(c *zulipapi.Call) (any, error) {
	in := struct {
		Markdown     bool            `json:"apply_markdown"`
		Gravatar     *bool           `json:"client_gravatar"`
		Public       bool            `json:"all_public_streams"`
		Types        *[]string       `json:"event_types"`
		Fetch        *[]string       `json:"fetch_event_types"`
		Narrow       [][]string      `json:"narrow"`
		Life         lifetime        `json:"idle_queue_timeout"`
		Capabilities map[string]bool `json:"client_capabilities"`
		Subscribers  string          `json:"include_subscribers"`
		Slim         *bool           `json:"slim_presence"`
		Presence     *int64          `json:"presence_history_limit_days"`
	}{Life: lifetime(usualLife)}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Public && guest(c.User.Role) {
		return nil, zulipapi.Fail("User not authorized for this query")
	}
	o := options{SimplePresence: in.Capabilities["simplified_presence_events"], BulkDeletion: in.Capabilities["bulk_message_deletion"], IndividualEmoji: in.Capabilities["individual_emoji_changes"], ChannelTyping: in.Capabilities["stream_typing_notifications"], Public: in.Public, Markdown: in.Markdown, Gravatar: in.Gravatar == nil || *in.Gravatar, EmptyTopic: in.Capabilities["empty_topic_name"], Archived: in.Capabilities["archived_channels"], Deactivated: in.Capabilities["include_deactivated_groups"], Client: c.Client()}
	if in.Types != nil {
		o.Types = append([]string{}, *in.Types...)
	}
	for i, term := range in.Narrow {
		if len(term) != 2 {
			return nil, zulipapi.Fail(fmt.Sprintf("Invalid narrow[%d]: Value error, element is not a string pair", i))
		}
		o.Narrow = append(o.Narrow, [2]string{term[0], term[1]})
	}
	if err := checkNarrow(o.Narrow); err != nil {
		return nil, err
	}
	if data, err := json.Marshal(o); err != nil || len(data) > mostOptions {
		return nil, zulipapi.Fail("There are too many event types or filters.")
	}
	fetch := in.Types
	if in.Fetch != nil {
		fetch = in.Fetch
	}
	// "partial" lets a server leave out people in large channels. This one doesn't.
	wishes := Wishes{Templates: in.Capabilities["linkifier_url_template"], SlimPresence: in.Slim != nil && *in.Slim, PresenceDays: in.Presence, Archived: o.Archived, Subscribers: in.Subscribers == "true" || in.Subscribers == "partial", Unset: in.Capabilities["notification_settings_null"], Deactivated: o.Deactivated, EmptyTopic: o.EmptyTopic, Messages: fetch == nil || slices.Contains(*fetch, "message")}
	name := newName()
	life := time.Duration(in.Life)
	state := zulipapi.Versions()
	state["queue_id"], state["idle_queue_timeout_secs"] = name, int64(life/time.Second)
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
	defer cancel()
	// The queue begins at what this transaction sees, and so does the state. Events that
	// it sees and that have no place yet are in the state too.
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var place int64
		err := tx.QueryRow(ctx, `INSERT INTO event_queues (name, user_id, options, started, place, known, lifetime)
			SELECT $1, $2, $3, last, last, ARRAY(SELECT row_id FROM events WHERE place IS NULL), $4 FROM event_log RETURNING place`,
			name, c.User.ID, o, life).Scan(&place)
		if err != nil {
			return err
		}
		state["last_event_id"] = place * steps
		for _, kind := range slices.Sorted(maps.Keys(s.states)) {
			if kind == "muted_topics" && fetch != nil && slices.Contains(*fetch, "user_topic") {
				continue // the newer one has them too
			}
			if fetch == nil || slices.Contains(*fetch, kind) {
				if err := s.states[kind](ctx, tx, c, wishes, state); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Whoever has too many loses those that were unused for the longest time. Their
	// programs register again. After the commit, so that nobody misses another's.
	_, err = s.DB.Exec(ctx, `DELETE FROM event_queues WHERE name IN (
		SELECT name FROM event_queues WHERE user_id = $1 ORDER BY seen_at DESC, name OFFSET $2 FOR UPDATE SKIP LOCKED)`, c.User.ID, mostQueues)
	return state, err
}

func (s *Service) remove(c *zulipapi.Call) (any, error) {
	var in struct {
		Queue string `json:"queue_id"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	return nil, s.Auth.Begin(c.Request.Context(), func(tx pgx.Tx) error {
		done, err := tx.Exec(c.Request.Context(), "DELETE FROM event_queues WHERE name = $1 AND user_id = $2", savable(in.Queue), c.User.ID)
		if err == nil && done.RowsAffected() == 0 {
			err = badQueue(in.Queue)
		}
		return err
	})
}

// find returns a person's queue, after it has made sure that they still have access.
// last is the newest place in the log.
func (s *Service) find(c *zulipapi.Call, db sender, name string) (q *queue, until *time.Time, last int64, err error) {
	q = &queue{person: c.User.ID, domain: s.Domain(c)}
	batch := &pgx.Batch{}
	now := auth.Still(batch, c.User)
	var removed int64
	known := true
	batch.Queue("SELECT name, options, started, place, known, last, removed FROM event_queues, event_log WHERE name = $1 AND user_id = $2", savable(name), c.User.ID).QueryRow(func(row pgx.Row) error {
		err := row.Scan(&q.name, &q.options, &q.started, &q.place, &q.known, &last, &removed)
		if errors.Is(err, pgx.ErrNoRows) {
			known = false
			return nil
		}
		return err
	})
	switch err := db.SendBatch(c.Request.Context(), batch).Close(); {
	case err != nil:
		return nil, nil, 0, err
	case !now.OK:
		return nil, nil, 0, c.SignedOut()
	case !known || q.place < removed:
		return nil, nil, 0, badQueue(name)
	}
	q.guest = guest(now.Role)
	q.wide = (q.Public || len(q.Narrow) > 0) && !guest(now.Role)
	return q, now.Until, last, nil
}

// sender is the database, or one state of it.
type sender interface {
	SendBatch(ctx context.Context, batch *pgx.Batch) pgx.BatchResults
}

func (s *Service) get(c *zulipapi.Call) (any, error) {
	var in struct {
		Queue     string `json:"queue_id"`
		Last      *int64 `json:"last_event_id"`
		DontBlock bool   `json:"dont_block"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Last == nil {
		return nil, zulipapi.Fail("Missing 'last_event_id' argument")
	}
	ctx := c.Request.Context()
	limit := time.Now().Add(patience())
	if in.DontBlock {
		limit = time.Now().Add(10 * time.Second) // to read the log
	}
	// The server ends answers that take too long, counted from here.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(limit.Add(5 * time.Minute))
	after := int64(-1)
	heartbeat := func(place int64) (any, error) {
		return map[string]any{"events": []any{map[string]any{"type": "heartbeat", "id": beat(place, *in.Last)}}}, nil
	}
	for {
		if after >= 0 && !time.Now().Before(limit) {
			return heartbeat(after) // it's far behind, and goes on from there
		}
		asked := s.reached()
		q, until, last, err := s.find(c, s.DB, in.Queue)
		if err != nil {
			return nil, err
		}
		if after < 0 {
			if after, err = s.confirm(q, *in.Last, last); err != nil {
				return nil, err
			}
		}
		q.place = max(q.place, *in.Last/steps)
		w, next := s.enter(q, after, asked)
		if next == recheck {
			continue
		}
		if next == readLog {
			events, reached, err := s.read(c, q, after)
			if err != nil {
				return nil, err
			}
			if len(events) > 0 {
				return map[string]any{"events": events}, nil
			}
			after = reached
			continue
		}
		end := limit
		if until != nil && until.Before(end) {
			end = *until
		}
		if in.DontBlock {
			end = time.Time{}
		}
		timer := time.NewTimer(time.Until(end))
		select {
		case <-w.done:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		reached := s.leave(w)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case w.why == again:
			continue
		case until != nil && !time.Now().Before(*until):
			return heartbeat(w.after) // the session has ended, and the next request hears it
		case len(w.found) > 0:
			list, err := s.answer(c, q, w.found)
			if err != nil {
				return nil, err
			}
			if len(list) > 0 {
				return map[string]any{"events": list}, nil
			}
			after = w.found[len(w.found)-1].place // nothing is left of them
			continue
		case w.why == replaced, in.DontBlock:
			return map[string]any{"events": []any{}}, nil
		}
		return heartbeat(reached)
	}
}

// beat is the number of a heartbeat for a program that knows everything up to place. It
// is larger than the last one that it has.
func beat(place, last int64) int64 {
	step := int64(beats)
	if last/steps == place {
		step = min(max(step, last%steps+1), steps-1)
	}
	return place*steps + step
}

// confirm checks how far a program says that it knows, and returns the place. newest is
// the newest one in the log.
func (s *Service) confirm(q *queue, last, newest int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	confirmed := max(q.place, s.used[q.name])
	if w := s.waiting[q.name]; w != nil {
		confirmed = max(confirmed, w.queue.place)
	}
	// Some programs don't look at the number that they got when they registered.
	if last == -1 && confirmed == q.started {
		last = q.started * steps
	}
	place := last / steps
	switch {
	case last < 0 || place < confirmed:
		return 0, zulipapi.Fail(fmt.Sprintf("An event newer than %d has already been pruned!", last))
	case place > newest:
		return 0, zulipapi.Fail(fmt.Sprintf("Event %d was not in this queue", last))
	}
	s.used[q.name] = place
	return place, nil
}

// read finds events for a queue in the log, with the rights of now. If there are none,
// reached says how far it has looked.
func (s *Service) read(c *zulipapi.Call, q *queue, after int64) (list []any, reached int64, err error) {
	ctx := c.Request.Context()
	err = s.view(ctx, func(tx pgx.Tx) error {
		// Access and events come from the same moment.
		q, _, last, err := s.find(c, tx, q.name)
		if err != nil {
			return err
		}
		if q.Types != nil && len(q.Types) == 0 {
			reached = last
			return nil
		}
		var removed int64
		var full bool
		// A full look ends at its last event, and any other at the end of the log.
		err = tx.QueryRow(ctx, `SELECT l.removed, coalesce(e.place, l.last), e.place IS NOT NULL FROM event_log l
			LEFT JOIN LATERAL (SELECT place FROM events WHERE place > $1 ORDER BY place OFFSET $2 - 1 LIMIT 1) e ON true`, after, atOnce).Scan(&removed, &reached, &full)
		if err != nil {
			return err
		}
		if removed > after {
			return badQueue(q.name)
		}
		rows, err := tx.Query(ctx, "SELECT place, row_id, message_id, queue, local_id FROM told_since($1, $2, $3, $4)", q.person, after, atOnce, q.wide)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*event, error) {
			e := event{kind: "message"}
			return &e, row.Scan(&e.place, &e.row, &e.messageID, &e.queue, &e.local)
		})
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT place, row_id, kind, coalesce(op, ''), coalesce(object_id, 0), coalesce(property, ''), coalesce(note, ''), about, public, hidden
			FROM told_about_since($1, $2, $3)`, q.person, after, atOnce)
		if err != nil {
			return err
		}
		changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*event, error) {
			c := Change{}
			e := event{change: &c, fromLog: true}
			err := row.Scan(&e.place, &e.row, &e.kind, &c.Op, &c.Object, &c.Property, &c.Note, &c.About, &c.Everyone, &e.hidden)
			c.Kind = e.kind
			return &e, err
		})
		if err != nil {
			return err
		}
		changes = slices.DeleteFunc(changes, func(e *event) bool { return !q.takes(e.kind) })
		found = append(found, changes...)
		slices.SortFunc(found, func(a, b *event) int { return cmp.Compare(a.place, b.place) })
		if err := s.fill(ctx, tx, found); err != nil {
			return err
		}
		found = slices.DeleteFunc(found, func(e *event) bool { return q.wants(e, after) != yes })
		list, err = s.render(ctx, tx, q, found)
		return err
	})
	return list, max(reached, after), err
}

// sent is an event of a message in Zulip's format.
type sent struct {
	ID      int64           `json:"id"`
	Type    string          `json:"type"`
	Message json.RawMessage `json:"message"`
	Flags   []string        `json:"flags"`
	Local   *string         `json:"local_message_id,omitempty"`
}

// message is what the program gets for the event of a message.
func (q *queue) message(e *event) (sent, error) {
	form, err := e.message.in(q.format())
	if err != nil {
		return sent{}, err
	}
	one := sent{ID: e.place * steps, Type: e.kind, Message: form.json, Flags: []string{}}
	if q.hasRead(e.message) {
		one.Flags = []string{"read"} // as it was sent. What changed since has its own events
	}
	one.Flags = append(one.Flags, e.message.mentions[q.person]...)
	if e.queue != nil && *e.queue == q.name && e.message.sender == q.person {
		one.Local = e.local
	}
	return one, nil
}

// answer makes what a waiting program gets. What depends on its person is read now,
// with the rights of now, so it can be nothing.
func (s *Service) answer(c *zulipapi.Call, q *queue, all []*event) (list []any, err error) {
	ctx := c.Request.Context()
	if !slices.ContainsFunc(all, func(e *event) bool { return e.message != nil || e.change != nil && e.change.personal() }) {
		return s.render(ctx, nil, q, all)
	}
	err = s.view(ctx, func(tx pgx.Tx) error {
		now, _, _, err := s.find(c, tx, q.name)
		if err != nil {
			return err
		}
		current, err := s.refresh(ctx, tx, now, all)
		if err != nil {
			return err
		}
		list, err = s.render(ctx, tx, now, current)
		return err
	})
	return list, err
}

// A send may still be in memory after an edit or deletion. Only replace our
// copy of the event, since other queues can be reading it too.
func (s *Service) refresh(ctx context.Context, tx pgx.Tx, q *queue, all []*event) ([]*event, error) {
	var ids []int64
	for _, e := range all {
		if e.message != nil {
			ids = append(ids, e.message.id)
		}
	}
	if len(ids) == 0 {
		return all, nil
	}
	var stale []int64
	err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT id FROM unnest($1::bigint[]) id
	LEFT JOIN messages m ON m.message_id = id WHERE m.message_id IS NULL OR m.last_edit_timestamp IS NOT NULL)`, ids).Scan(&stale)
	if err != nil || len(stale) == 0 {
		return all, err
	}
	fresh, err := s.Messages(ctx, tx, stale)
	if err != nil {
		return nil, err
	}
	changed := map[int64]*Message{}
	for _, id := range stale {
		changed[id] = nil
	}
	for _, m := range fresh {
		changed[m.id] = m
	}
	current := make([]*event, 0, len(all))
	for _, e := range all {
		if e.message == nil {
			current = append(current, e)
			continue
		}
		m, ok := changed[e.message.id]
		if !ok {
			current = append(current, e)
			continue
		}
		if m == nil {
			continue
		}
		one := *e
		one.message = m
		if q.wants(&one, 0) == yes {
			current = append(current, &one)
		}
	}
	return current, nil
}
