// Adapted from Zulip: zerver/views/message_flags.py, zerver/actions/message_flags.py,
// zerver/views/read_receipts.py, zerver/lib/message.py and zerver/models/clients.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The database keeps ranges of what someone
// has read, and nobody hears whether a message exists that they may not read.

package messages

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

var (
	// allFlags are Zulip's flags, in its order.
	allFlags      = []string{"read", "starred", "collapsed", "mentioned", "stream_wildcard_mentioned", "topic_wildcard_mentioned", "group_mentioned", "force_expand", "force_collapse", "has_alert_word", "historical"}
	editableFlags = allFlags[:3]
	mentionFlags  = allFlags[3:7]
	textFlags     = append(slices.Clone(mentionFlags), "has_alert_word") // what the text of a message brings
)

// readBySender says whether people write with this program, so that they have read what
// they send with it. Newer programs say it themselves.
func readBySender(client string) bool {
	return slices.Contains([]string{"zulipandroid", "zulipios", "zulipdesktop", "zulipmobile", "zulipelectron", "zulipterminal", "snipe", "website", "ios", "android"}, strings.ToLower(client))
}

// change adds a flag to messages or removes it. It returns how many it changed, and the
// channels where nothing can be unread because the person isn't in them.
func (s *Service) change(ctx context.Context, tx pgx.Tx, person int64, op, flag string, ids []int64) (changed int, ignored []int64, err error) {
	ignored = []int64{}
	if !slices.Contains(allFlags, flag) {
		return 0, nil, zulipapi.Fail("Invalid flag: '" + flag + "'")
	}
	if !slices.Contains(editableFlags, flag) {
		return 0, nil, zulipapi.Fail("Flag not editable: '" + flag + "'")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if flag == "read" && op != "add" {
		// Subscriptions, channels, then messages, as a move locks channels before messages.
		for _, lock := range []string{
			"SELECT FROM subscriptions WHERE user_id = $1 AND active AND channel_id IN (SELECT channel_id FROM messages WHERE message_id = ANY($2)) ORDER BY channel_id FOR SHARE",
			"SELECT FROM channels WHERE $1::bigint IS NOT NULL AND channel_id IN (SELECT channel_id FROM messages WHERE message_id = ANY($2)) ORDER BY channel_id FOR SHARE",
		} {
			if _, err := tx.Exec(ctx, lock, person, ids); err != nil {
				return 0, nil, err
			}
		}
	}
	if _, err := tx.Exec(ctx, "SELECT message_id FROM messages WHERE message_id = ANY($1) ORDER BY message_id FOR KEY SHARE", ids); err != nil {
		return 0, nil, err
	}
	query, args := "SELECT coalesce(cardinality(set_flag($1, $2, $3, $4)), 0)", []any{person, flag, op == "add", ids}
	switch {
	case flag == "read" && op == "add":
		query, args = "SELECT coalesce(cardinality(mark_read($1, $2)), 0)", []any{person, ids}
	case op == "add" || flag == "read":
		readable, err := access.Readable(ctx, tx, person, ids)
		if err != nil {
			return 0, nil, err
		}
		if len(readable) != len(ids) {
			return 0, nil, zulipapi.Fail("Invalid message(s)")
		}
		if flag == "read" {
			rows, err := tx.Query(ctx, `SELECT DISTINCT m.channel_id FROM messages m WHERE m.message_id = ANY($2) AND m.channel_id IS NOT NULL
				AND m.channel_id NOT IN (SELECT p.channel_id FROM places_of($1) p WHERE p.channel_id IS NOT NULL) ORDER BY 1`, person, ids)
			if err != nil {
				return 0, nil, err
			}
			if ignored, err = pgx.AppendRows(ignored, rows, pgx.RowTo[int64]); err != nil {
				return 0, nil, err
			}
			query, args = "SELECT coalesce(cardinality(mark_unread($1, $2)), 0)", []any{person, ids}
		}
	}
	err = tx.QueryRow(ctx, query, args...).Scan(&changed)
	return changed, ignored, err
}

func (s *Service) flag(c *zulipapi.Call) (any, error) {
	var in struct {
		Messages []int64 `json:"messages"`
		Op       string  `json:"op"`
		Flag     string  `json:"flag"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	var ignored []int64
	ctx := c.Request.Context()
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) (err error) {
		_, ignored, err = s.change(ctx, tx, c.User.ID, in.Op, in.Flag, in.Messages)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"messages": in.Messages, "ignored_because_not_subscribed_channels": ignored}, nil
}

func (s *Service) flagNarrow(c *zulipapi.Call) (any, error) {
	in := struct {
		Anchor text    `json:"anchor"`
		With   bool    `json:"include_anchor"`
		Before int64   `json:"num_before"`
		After  int64   `json:"num_after"`
		Narrow filters `json:"narrow"`
		Op     string  `json:"op"`
		Flag   string  `json:"flag"`
	}{With: true}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	for _, one := range []struct {
		name string
		n    int64
	}{{"num_after", in.After}, {"num_before", in.Before}} {
		if one.n < 0 {
			return nil, zulipapi.Fail(one.name + " is too small")
		}
	}
	from, err := readAnchor((*string)(&in.Anchor), nil, false)
	if err != nil {
		return nil, err
	}
	if in.Before > 0 && in.After > 0 && !in.With {
		return nil, zulipapi.Fail("The anchor can only be excluded at an end of the range")
	}
	before := min(in.Before, max(maxAtOnce-in.After, maxAtOnce/2))
	after := min(in.After, maxAtOnce-before)

	answer := map[string]any{"first_processed_id": nil, "last_processed_id": nil}
	ctx, cancel := s.searchContext(c.Request.Context(), in.Narrow)
	defer cancel()
	err = s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		n, err := s.narrow(ctx, tx, c, in.Narrow)
		if err != nil {
			return err
		}
		found := page{oldest: true, newest: true}
		if !n.nothing {
			if found, err = n.page(ctx, tx, from, int(before), int(after), in.With); err != nil {
				return err
			}
		}
		changed, ignored, err := s.change(ctx, tx, c.User.ID, in.Op, in.Flag, found.ids)
		if err != nil {
			return err
		}
		answer["processed_count"], answer["updated_count"], answer["ignored_because_not_subscribed_channels"] = len(found.ids), changed, ignored
		answer["found_oldest"], answer["found_newest"] = found.oldest, found.newest
		if len(found.ids) > 0 {
			answer["first_processed_id"], answer["last_processed_id"] = found.ids[0], found.ids[len(found.ids)-1]
		}
		return nil
	})
	return answer, searchError(ctx, in.Narrow, err)
}

func (s *Service) readAll(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT mark_all_read($1)", c.User.ID)
		return err
	})
	return map[string]any{"complete": true}, err
}

func (s *Service) readChannel(c *zulipapi.Call) (any, error) {
	var in struct {
		Channel int64 `json:"stream_id"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	return s.readPlace(c, in.Channel, nil)
}

func (s *Service) readTopic(c *zulipapi.Call) (any, error) {
	var in struct {
		Channel int64  `json:"stream_id"`
		Topic   string `json:"topic_name"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Topic == "" { // Zulip marks the whole channel then
		return s.readPlace(c, in.Channel, nil)
	}
	if in.Topic == EmptyTopic {
		in.Topic = ""
	}
	return s.readPlace(c, in.Channel, &in.Topic)
}

func (s *Service) readPlace(c *zulipapi.Call, channel int64, topic *string) (any, error) {
	ctx := c.Request.Context()
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var open, exists bool
		// A null byte is in no topic.
		if topic != nil {
			clean := strings.ReplaceAll(*topic, "\x00", "\uFFFF")
			topic = &clean
		}
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2 AND can_open), $3::text IS NULL OR EXISTS (
			SELECT FROM received($1) r JOIN messages m ON m.channel_id = $2 AND lower(m.topic) = lower($3) AND m.arrival > r.after AND m.arrival <= coalesce(r.until, `+noEnd+`)
			WHERE r.channel_id = $2)`, c.User.ID, channel, topic).Scan(&open, &exists)
		if err != nil {
			return err
		}
		if !open {
			return zulipapi.Fail("Invalid channel ID")
		}
		if !exists {
			return zulipapi.Fail("No such topic '" + *topic + "'")
		}
		_, err = tx.Exec(ctx, "SELECT mark_channel_read($1, $2, $3)", c.User.ID, channel, topic)
		return err
	})
}

// receipts is who has read a message: those who got it and are still there, without
// its sender.
func (s *Service) receipts(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	readers := []int64{}
	err := s.view(ctx, func(tx pgx.Tx) error {
		ids, err := access.Readable(ctx, tx, c.User.ID, []int64{c.ID("message_id")})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return zulipapi.Fail("Invalid message(s)")
		}
		rows, err := tx.Query(ctx, `SELECT a.person FROM messages m CROSS JOIN LATERAL audience(m.message_id) AS a(person)
			WHERE m.message_id = $1 AND a.person <> m.sender_id AND in_a_range(a.person, coalesce(m.channel_id * 2, m.conversation_id * 2 + 1), m.message_id)
				AND (m.channel_id IS NULL OR EXISTS (SELECT FROM channel_times t WHERE t.user_id = a.person AND t.channel_id = m.channel_id
					AND m.arrival > t.after AND m.arrival <= coalesce(t.until, `+noEnd+`)))
				AND (SELECT coalesce((settings->>'send_read_receipts')::boolean, true) FROM users WHERE user_id = a.person)
				AND NOT EXISTS (SELECT FROM user_mutes WHERE (user_id, muted) IN ((a.person, $2), ($2, a.person)))
			ORDER BY a.person`, ids[0], c.User.ID)
		if err != nil {
			return err
		}
		readers, err = pgx.AppendRows(readers, rows, pgx.RowTo[int64])
		return err
	})
	return map[string]any{"user_ids": readers}, err
}

// flags returns the flags of messages that someone may read, in Zulip's order.
func flags(ctx context.Context, tx pgx.Tx, person int64, ids []int64) (map[int64][]string, error) {
	rows, err := tx.Query(ctx, `WITH mine AS MATERIALIZED (SELECT * FROM received($1)), unread AS MATERIALIZED (SELECT unread_among($1, $2) AS id)
		SELECT m.message_id, coalesce(f.flags, '{}') || CASE WHEN m.message_id IN (SELECT id FROM unread) THEN '{}' ELSE '{read}'::text[] END
			|| CASE WHEN m.channel_id IS NULL OR EXISTS (SELECT FROM mine r WHERE r.channel_id = m.channel_id AND m.arrival > r.after AND m.arrival <= coalesce(r.until, `+noEnd+`))
				THEN '{}' ELSE '{historical}'::text[] END
		FROM messages m LEFT JOIN message_flags f ON f.user_id = $1 AND f.message_id = m.message_id WHERE m.message_id = ANY($2)`, person, ids)
	if err != nil {
		return nil, err
	}
	all := map[int64][]string{}
	var id int64
	var some []string
	_, err = pgx.ForEachRow(rows, []any{&id, &some}, func() error {
		slices.SortFunc(some, func(a, b string) int {
			return cmp.Compare(slices.Index(allFlags, a), slices.Index(allFlags, b))
		})
		all[id] = wireFlags(append([]string{}, some...)) // programs need the list, even if it's empty
		return nil
	})
	return all, err
}

func wireFlags(flags []string) []string {
	if slices.Contains(flags, "stream_wildcard_mentioned") || slices.Contains(flags, "topic_wildcard_mentioned") {
		return append(flags, "wildcard_mentioned")
	}
	return flags
}

// mostUnread is how many unread messages a program gets when it registers.
const mostUnread = 50000

// unread is a message that someone hasn't read, as programs need it to count.
type unread struct {
	id        int64
	channel   *int64
	topic     string
	people    []int64 // of the conversation
	muted     bool    // its channel or topic is
	mentioned bool
}

// others are the people of the conversation without this one.
func (u *unread) others(person int64) []int64 {
	return slices.DeleteFunc(slices.Clone(u.people), func(id int64) bool { return id == person })
}

func collectUnread(rows pgx.Rows, err error) ([]unread, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (u unread, err error) {
		var some []string
		err = row.Scan(&u.id, &u.channel, &u.topic, &u.people, &u.muted, &some)
		for _, flag := range mentionFlags {
			// One of everybody doesn't count where someone wants to hear nothing.
			personal := flag == "mentioned" || flag == "group_mentioned"
			u.mentioned = u.mentioned || slices.Contains(some, flag) && (personal || !u.muted)
		}
		return u, err
	})
}

const (
	unreadColumns = "SELECT u.message_id, u.channel_id, coalesce(u.topic, ''), v.people, coalesce(CASE WHEN s.muted THEN coalesce(t.policy, 1) ELSE t.policy END = 1, false), coalesce(f.flags, '{}')"
	unreadJoins   = ` LEFT JOIN conversations v ON v.conversation_id = u.conversation_id LEFT JOIN subscriptions s ON s.user_id = $1 AND s.channel_id = u.channel_id
		LEFT JOIN user_topics t ON t.user_id = $1 AND t.channel_id = u.channel_id AND lower(t.topic) = lower(u.topic)
		LEFT JOIN message_flags f ON f.user_id = $1 AND f.message_id = u.message_id ORDER BY u.message_id`
)

// allUnread returns the newest unread messages, the oldest of them first. It looks at
// the newest numbers, and then at more if those weren't enough.
func allUnread(ctx context.Context, tx pgx.Tx, person int64) (all []unread, err error) {
	var newest int64
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(message_id), 0) FROM messages").Scan(&newest); err != nil {
		return nil, err
	}
	for window := int64(2 * mostUnread); ; window *= 8 {
		since := max(0, newest-window)
		var count int
		if since > 0 {
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM unread_messages($1, $2, $3)", person, since, mostUnread).Scan(&count); err != nil {
				return nil, err
			}
		}
		if since == 0 || count == mostUnread {
			rows, err := tx.Query(ctx, unreadColumns+" FROM unread_messages($1, $2, $3) u"+unreadJoins, person, since, mostUnread)
			return collectUnread(rows, err)
		}
	}
}

func (s *Service) liveFlags(live *events.Service) {
	live.State("update_message_flags", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w events.Wishes, state map[string]any) error {
		if !w.Messages {
			return nil // without new messages, no program can keep it right
		}
		all, err := allUnread(ctx, tx, c.User.ID)
		state["unread_msgs"] = count(all, c.User.ID, w.EmptyTopic)
		return err
	})
	live.State("starred_messages", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		rows, err := tx.Query(ctx, `SELECT may_read($1, ARRAY(SELECT message_id FROM message_flags WHERE user_id = $1 AND 'starred' = ANY(flags))) AS id ORDER BY id`, c.User.ID)
		if err != nil {
			return err
		}
		state["starred_messages"], err = pgx.AppendRows([]int64{}, rows, pgx.RowTo[int64])
		return err
	})
	live.Kind("update_message_flags", func(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		if c.About == nil {
			c.About = []int64{}
		}
		body := map[string]any{"op": c.Op, "operation": c.Op, "flag": c.Property, "messages": c.About, "all": false}
		if c.Op == "remove" && c.Property == "read" && to != nil {
			rows, err := tx.Query(ctx, unreadColumns+` FROM (SELECT m.* FROM messages m WHERE m.message_id IN (SELECT may_read($1, $2))) u`+unreadJoins, to.ID, c.About)
			all, err := collectUnread(rows, err)
			if err != nil {
				return nil, err
			}
			if len(all) == 0 {
				return nil, nil
			}
			// Without those that they can't read any more. Another event has marked these
			// as read since then.
			details, still := map[string]any{}, []int64{}
			for _, u := range all {
				still = append(still, u.id)
				one := map[string]any{"type": "private", "user_ids": u.others(to.ID)}
				if u.channel != nil {
					if u.topic == "" && !to.EmptyTopic {
						u.topic = EmptyTopic
					}
					one = map[string]any{"type": "stream", "stream_id": *u.channel, "topic": u.topic, "unmuted_stream_msg": !u.muted}
				}
				if u.mentioned {
					one["mentioned"] = true
				}
				details[strconv.FormatInt(u.id, 10)] = one
			}
			body["message_details"], body["messages"] = details, still
		}
		return []map[string]any{body}, nil
	})
}

// count sorts unread messages by where they are, as Zulip does for programs.
func count(all []unread, person int64, emptyTopic bool) map[string]any {
	type channelTopic struct {
		channel int64
		topic   string
	}
	type place struct {
		Channel int64   `json:"stream_id"`
		Topic   string  `json:"topic"`
		IDs     []int64 `json:"unread_message_ids"`
	}
	type partner struct {
		Other  int64   `json:"other_user_id"`
		Sender int64   `json:"sender_id"` // the same, for old programs
		IDs    []int64 `json:"unread_message_ids"`
	}
	type group struct {
		People string  `json:"user_ids_string"`
		IDs    []int64 `json:"unread_message_ids"`
	}
	topics, partners, groups := map[channelTopic]*place{}, map[int64]*partner{}, map[string]*group{}
	mentions, total := []int64{}, 0
	for _, u := range all {
		if u.mentioned {
			mentions = append(mentions, u.id)
		}
		if !u.muted {
			total++
		}
		others := u.others(person)
		switch {
		case u.channel != nil:
			if u.topic == "" && !emptyTopic {
				u.topic = EmptyTopic
			}
			at := channelTopic{*u.channel, strings.ToLower(u.topic)}
			if topics[at] == nil {
				topics[at] = &place{Channel: at.channel, Topic: u.topic}
			}
			topics[at].IDs = append(topics[at].IDs, u.id)
		case len(others) <= 1:
			other := person
			if len(others) == 1 {
				other = others[0]
			}
			if partners[other] == nil {
				partners[other] = &partner{Other: other, Sender: other}
			}
			partners[other].IDs = append(partners[other].IDs, u.id)
		default:
			names := strings.ReplaceAll(strings.Trim(fmt.Sprint(u.people), "[]"), " ", ",")
			if groups[names] == nil {
				groups[names] = &group{People: names}
			}
			groups[names].IDs = append(groups[names].IDs, u.id)
		}
	}
	places := []*place{}
	for _, at := range slices.SortedFunc(maps.Keys(topics), func(a, b channelTopic) int {
		return cmp.Or(cmp.Compare(a.channel, b.channel), cmp.Compare(a.topic, b.topic))
	}) {
		places = append(places, topics[at])
	}
	return map[string]any{
		"streams":  places,
		"pms":      inOrder(partners),
		"huddles":  inOrder(groups),
		"mentions": mentions, "count": total, "old_unreads_missing": len(all) == mostUnread,
	}
}

// inOrder returns the values in the order of their keys.
func inOrder[K cmp.Ordered, V any](all map[K]V) []V {
	list := []V{}
	for _, key := range slices.Sorted(maps.Keys(all)) {
		list = append(list, all[key])
	}
	return list
}
