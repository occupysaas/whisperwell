// Adapted from Zulip: zerver/views/typing.py and zerver/actions/typing.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with the same rules as for sending.

package messages

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// How programs time what they say about typing, in milliseconds.
const (
	TypingExpires = 45000 // without another start, they stopped
	TypingRepeats = 30000 // between two starts of someone who goes on
	TypingStops   = 12000 // without a key, they stopped
)

// mostTyping is how many people a channel can have before nobody hears who is typing in it.
const mostTyping = 100

const hearsTyping = "coalesce((u.settings->>'receives_typing_notifications')::boolean, true)"

var (
	errNoChannelTyping = zulipapi.Fail("User has disabled typing notifications for channel messages")
	errNoDirectTyping  = zulipapi.Fail("User has disabled typing notifications for direct messages")
)

// maySayTyping returns an error if the person doesn't want others to know.
func maySayTyping(ctx context.Context, tx pgx.Tx, person int64, channel bool) error {
	var channels, direct bool
	err := tx.QueryRow(ctx, `SELECT coalesce((settings->>'send_stream_typing_notifications')::boolean, true),
		coalesce((settings->>'send_private_typing_notifications')::boolean, true) FROM users WHERE user_id = $1`, person).Scan(&channels, &direct)
	switch {
	case err != nil:
		return err
	case channel && !channels:
		return errNoChannelTyping
	case !channel && !direct:
		return errNoDirectTyping
	}
	return nil
}

// tooMany says whether a channel has more people than hear about typing.
func tooMany(ctx context.Context, tx pgx.Tx, channel int64) (many bool, err error) {
	err = tx.QueryRow(ctx, `SELECT count(*) > $2 FROM (SELECT FROM subscriptions s JOIN users u USING (user_id)
		WHERE s.channel_id = $1 AND s.active AND u.active LIMIT $2 + 1) AS first`, channel, mostTyping).Scan(&many)
	return many, err
}

// typing tells others that someone began or stopped writing a message. Nothing else is saved.
func (s *Service) typing(c *zulipapi.Call) (any, error) {
	in := struct {
		To      *[]int64 `json:"to"`
		Op      string   `json:"op"`
		Type    string   `json:"type"`
		Channel *int64   `json:"stream_id"`
		Topic   *string  `json:"topic"`
	}{Type: "direct"}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx, me := c.Request.Context(), c.User.ID
	if in.Type == "direct" {
		if in.To == nil {
			return nil, zulipapi.Fail("Missing 'to' argument")
		}
		if len(*in.To) == 0 {
			return nil, zulipapi.Fail("Empty 'to' list")
		}
		if len(*in.To) > maxPeople {
			return nil, zulipapi.Fail(fmt.Sprintf("A message can go to at most %d people at once.", maxPeople))
		}
		return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
			if err := maySayTyping(ctx, tx, me, false); err != nil {
				return err
			}
			var missing *int64
			if err := tx.QueryRow(ctx, "SELECT (SELECT id FROM unnest($1::bigint[]) WITH ORDINALITY AS t(id, n) WHERE NOT EXISTS (SELECT FROM users WHERE user_id = id) ORDER BY n LIMIT 1)", *in.To).Scan(&missing); err != nil {
				return err
			}
			if missing != nil {
				return zulipapi.Fail(fmt.Sprintf("Invalid user ID %d", *missing))
			}
			all := append(slices.Clone(*in.To), me)
			slices.Sort(all)
			all = slices.Compact(all)
			var others bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE user_id = ANY($1) AND user_id <> $2 AND bot_type IS NULL)", all, me).Scan(&others); err != nil {
				return err
			}
			if c.User.BotType == 0 && others {
				if err := mayWrite(ctx, tx, me, all); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `INSERT INTO events (kind, op, object_id, property, about, people)
				SELECT 'typing', $1, $2, 'direct', $3, array_agg(u.user_id) FROM users u WHERE u.user_id = ANY($3) AND u.active AND `+hearsTyping+` HAVING count(*) > 0`, in.Op, me, all)
			return err
		})
	}
	if in.Channel == nil {
		return nil, zulipapi.Fail("Missing 'stream_id' argument")
	}
	if in.Topic == nil {
		return nil, zulipapi.Fail("Missing topic")
	}
	topic, err := cleanTopic(*in.Topic)
	if err != nil {
		return nil, err
	}
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := maySayTyping(ctx, tx, me, true); err != nil {
			return err
		}
		var why, name string
		err := tx.QueryRow(ctx, "SELECT why_not_send($1, channel_id, $3), name FROM channels WHERE channel_id = $2", me, *in.Channel, topic).Scan(&why, &name)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && why == "unknown" {
			return zulipapi.Fail("Invalid channel ID")
		}
		if err != nil {
			return err
		}
		switch why {
		case "":
		case "channel":
			return zulipapi.Fail("Not authorized to send to channel '" + name + "'")
		default:
			return refusal(why)
		}
		if quiet, err := tooMany(ctx, tx, *in.Channel); err != nil || quiet {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO events (kind, op, object_id, property, about, note, people)
			SELECT 'typing', $1, $2, 'stream', ARRAY[$3::bigint], $4, array_agg(u.user_id) FILTER (WHERE `+hearsTyping+`)
			FROM subscriptions s JOIN users u USING (user_id) WHERE s.channel_id = $3 AND s.active AND u.active
			HAVING count(*) FILTER (WHERE `+hearsTyping+`) > 0`, in.Op, me, *in.Channel, topic)
		return err
	})
}

// typingEdit tells others that someone began or stopped changing their message.
func (s *Service) typingEdit(c *zulipapi.Call) (any, error) {
	var in struct {
		Op string `json:"op"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx, me, id := c.Request.Context(), c.User.ID, c.ID("message_id")
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var mine, enabled, late bool
		var channel *int64
		err := tx.QueryRow(ctx, `SELECT m.sender_id = $1, allow_message_editing, m.channel_id,
			coalesce(extract(epoch FROM clock_timestamp() - m.sent_at) > message_content_edit_limit_seconds, false)
			FROM may_read($1, ARRAY[$2::bigint]) AS a(id) JOIN messages m ON m.message_id = a.id LEFT JOIN channels c USING (channel_id)
			CROSS JOIN message_settings WHERE c.archived IS NOT TRUE`, me, id).Scan(&mine, &enabled, &channel, &late)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return zulipapi.Fail("Invalid message(s)")
		case err != nil:
			return err
		case !enabled:
			return zulipapi.Fail("Your organization has turned off message editing")
		case !mine:
			return zulipapi.Fail("You don't have permission to edit this message")
		case late:
			return zulipapi.Fail("The time limit for editing this message has passed")
		}
		if err := maySayTyping(ctx, tx, me, channel != nil); err != nil {
			return err
		}
		if channel != nil {
			if quiet, err := tooMany(ctx, tx, *channel); err != nil || quiet {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO events (kind, op, object_id, about, people)
			SELECT 'typing_edit_message', $1, $2, ARRAY[$3::bigint], array_agg(u.user_id) FROM audience($2) a(id) JOIN users u ON u.user_id = a.id
			WHERE `+hearsTyping+` HAVING count(*) > 0`, in.Op, id, me)
		return err
	})
}

func readTyping(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	body := map[string]any{"op": c.Op, "message_type": c.Property}
	ids := []int64{c.Object}
	if c.Property == "stream" {
		var in bool
		if !to.ChannelTyping {
			return nil, nil
		}
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM subscriptions WHERE channel_id = $1 AND user_id = $2 AND active)", c.About[0], to.ID).Scan(&in); err != nil || !in {
			return nil, err
		}
		body["stream_id"], body["topic"] = c.About[0], c.Note
		if c.Note == "" && !to.EmptyTopic {
			body["topic"] = EmptyTopic
		}
	} else {
		ids = append(ids, c.About...)
	}
	rows, err := tx.Query(ctx, "SELECT user_id, email, email_visibility = 1 FROM users WHERE user_id = ANY($1) ORDER BY user_id", ids)
	if err != nil {
		return nil, err
	}
	recipients := []map[string]any{}
	var id int64
	var email string
	var everyone bool
	_, err = pgx.ForEachRow(rows, []any{&id, &email, &everyone}, func() error {
		person := map[string]any{"user_id": id, "email": people.Address(to.Domain, id, email, everyone)}
		if id == c.Object {
			body["sender"] = person
		}
		recipients = append(recipients, person)
		return nil
	})
	if c.Property == "direct" {
		body["recipients"] = recipients
	}
	return []map[string]any{body}, err
}

func readTypingEdit(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	var channel *int64
	var topic *string
	var heard []int64
	err := tx.QueryRow(ctx, `SELECT m.channel_id, m.topic, ARRAY(SELECT p.user_id FROM conversation_people p JOIN users u USING (user_id)
			WHERE p.conversation_id = m.conversation_id AND u.active AND `+hearsTyping+` ORDER BY p.user_id)
		FROM messages m WHERE m.message_id = $2 AND $1 IN (SELECT audience($2))`, to.ID, c.Object).Scan(&channel, &topic, &heard)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	recipient := map[string]any{"type": "direct", "user_ids": heard}
	if channel != nil {
		if *topic == "" && !to.EmptyTopic {
			*topic = EmptyTopic
		}
		recipient = map[string]any{"type": "channel", "channel_id": *channel, "topic": *topic}
	}
	return []map[string]any{{"op": c.Op, "sender_id": c.About[0], "message_id": c.Object, "recipient": recipient}}, nil
}
