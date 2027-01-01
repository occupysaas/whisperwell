// Adapted from Zulip: zerver/views/streams.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with the deletion in PostgreSQL.

package messages

import (
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// deleteTopic deletes what the administrator can read in a topic, the newest first. Each batch
// is a transaction of its own, so others wait only shortly, and a long topic can be continued.
func (s *Service) deleteTopic(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, &zulipapi.Error{Code: "UNAUTHORIZED_PRINCIPAL", Message: "Must be an organization administrator"}
	}
	var in struct {
		Topic *string `json:"topic_name"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Topic == nil {
		return nil, zulipapi.Fail("Missing 'topic_name' argument")
	}
	topic := *in.Topic
	if topic == EmptyTopic {
		topic = ""
	}
	const most = 500
	ctx, channel := c.Request.Context(), c.ID("stream_id")
	began := time.Now()
	// Only what is there at the start. What comes later, also by a move, stays.
	var doomed []int64
	for first := true; first || len(doomed) > 0; first = false {
		if time.Since(began) > 40*time.Second {
			return map[string]any{"complete": false}, nil
		}
		var found []int64
		var part int
		err := s.People.Auth.Administer(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
			var open bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channels_for($1) WHERE channel_id = $2 AND can_open)", u.ID, channel).Scan(&open); err != nil {
				return err
			}
			if !open {
				return zulipapi.Fail("Invalid channel ID")
			}
			// This stops sends and moves until the batch is done.
			if _, err := tx.Exec(ctx, "SELECT FROM channels WHERE channel_id = $1 FOR NO KEY UPDATE", channel); err != nil {
				return err
			}
			const readable = ` FROM messages m JOIN readable($1) r USING (channel_id) WHERE m.channel_id = $2 AND lower(m.topic) = lower($3)
				AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until)`
			found = doomed
			if first {
				if err := tx.QueryRow(ctx, "SELECT ARRAY(SELECT m.message_id"+readable+" ORDER BY m.message_id DESC)", u.ID, channel, topic).Scan(&found); err != nil {
					return err
				}
			}
			part = min(most, len(found))
			rows, err := tx.Query(ctx, "SELECT message_id FROM messages WHERE message_id IN (SELECT m.message_id"+readable+" AND m.message_id = ANY($4)) ORDER BY message_id FOR UPDATE",
				u.ID, channel, topic, found[:part])
			if err != nil {
				return err
			}
			gone, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			if err != nil {
				return err
			}
			batch := &pgx.Batch{}
			batch.Queue(`SELECT append_audit('messages', 'messages', 'DELETE',
				jsonb_build_object('id', message_id, 'sender_id', sender_id, 'channel_id', channel_id, 'conversation_id', conversation_id),
				NULL, ARRAY[]::text[], NULL) FROM messages WHERE message_id = ANY($1) ORDER BY message_id`, gone)
			batch.Queue("SELECT delete_messages($1, $2) WHERE cardinality($2::bigint[]) > 0", channel, gone)
			// Nobody keeps a setting for a topic in which they can't read anything any more. With
			// each batch, because the request can end after any.
			batch.Queue(`SELECT set_topic(t.user_id, $1, $2, 0::smallint) FROM (SELECT user_id FROM user_topics WHERE channel_id = $1 AND lower(topic) = lower($2) ORDER BY user_id) t
				WHERE NOT EXISTS (SELECT FROM messages m JOIN readable(t.user_id) r USING (channel_id) WHERE m.channel_id = $1 AND lower(m.topic) = lower($2)
					AND m.arrival > r.after AND (r.until IS NULL OR m.arrival <= r.until))`, channel, topic)
			return tx.SendBatch(ctx, batch).Close()
		})
		if err != nil {
			return nil, err
		}
		doomed = found[part:]
	}
	return map[string]any{"complete": true}, nil
}
