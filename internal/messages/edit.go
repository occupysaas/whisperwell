// Adapted from Zulip: zerver/actions/message_edit.py, zerver/actions/message_delete.py,
// zerver/views/message_edit.py and zerver/lib/message.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go with history in PostgreSQL.

package messages

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/previews"
	"github.com/occupysaas/whisperwell/internal/store"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type revision struct {
	Editor     int64   `json:"user_id"`
	Timestamp  int64   `json:"timestamp"`
	Content    string  `json:"prev_content,omitempty"`
	HTML       string  `json:"prev_rendered_content,omitempty"`
	PrevTopic  *string `json:"prev_topic,omitempty"`
	Topic      *string `json:"topic,omitempty"`
	PrevStream *int64  `json:"prev_stream,omitempty"`
	Stream     *int64  `json:"stream,omitempty"`
}

type editRequest struct {
	Old     bool    `json:"send_notification_to_old_thread"`
	New     bool    `json:"send_notification_to_new_thread"`
	Content *string `json:"content"`
	Hash    *string `json:"prev_content_sha256"`
	Topic   *string `json:"topic"`
	Channel *int64  `json:"stream_id"`
	Mode    string  `json:"propagate_mode"`
}

func (s *Service) edit(c *zulipapi.Call) (any, error) {
	in := editRequest{New: true, Mode: "change_one"}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx, id, user := c.Request.Context(), c.ID("message_id"), c.User.ID
	out := map[string]any{}
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var source *int64
		if in.Topic != nil || in.Channel != nil {
			if err := tx.QueryRow(ctx, "SELECT (SELECT channel_id FROM messages WHERE message_id=$1)", id).Scan(&source); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('account administration'))"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SELECT channel_id FROM channels WHERE channel_id IN ($1,$2) ORDER BY channel_id FOR NO KEY UPDATE", source, in.Channel); err != nil {
				return err
			}
			// The channel locks stop sends and moves. Lock earlier rows before the anchor.
			if in.Mode == "change_all" && source != nil {
				if _, err := tx.Exec(ctx, `SELECT m.message_id FROM messages m JOIN readable($1) r USING(channel_id)
 WHERE m.channel_id=$2 AND m.message_id<$3 AND lower(m.topic)=(SELECT lower(topic) FROM messages WHERE message_id=$3)
 AND m.arrival>r.after AND (r.until IS NULL OR m.arrival<=r.until) ORDER BY m.message_id FOR UPDATE OF m`, user, source, id); err != nil {
					return err
				}
			}
		}
		if err := lockMessage(ctx, tx, c, id, true); err != nil {
			return err
		}
		var m message
		m.id = id
		// Zulip gives the editor twenty seconds to finish. Deletion has no grace period.
		var enabled, anyMessage, own, lateEdit, lateDelete bool
		var old, html string
		var version int32
		err := tx.QueryRow(ctx, `SELECT m.sender_id, m.channel_id, m.conversation_id, m.topic, m.content,
			coalesce(m.rendered_content, ''), coalesce(m.rendered_content_version, 0),
			allow_message_editing OR EXISTS (SELECT FROM message_parts p WHERE p.message_id = m.message_id),
			has_permission($2, 'can_delete_any_message_group') OR coalesce(is_in_group($2, c.can_delete_any_message_group), false),
			(m.sender_id = $2 OR (u.bot_type IS NOT NULL AND u.bot_owner_id IS NOT DISTINCT FROM $2)) AND
			(has_permission($2, 'can_delete_own_message_group') OR coalesce(is_in_group($2, c.can_delete_own_message_group), false)),
			-- A program shows what came of a click, which can be much later.
			coalesce(extract(epoch FROM clock_timestamp() - sent_at) > message_content_edit_limit_seconds::bigint + 20, false) AND NOT EXISTS (SELECT FROM message_parts p WHERE p.message_id = m.message_id),
			coalesce(extract(epoch FROM clock_timestamp() - sent_at) > message_content_delete_limit_seconds, false) AND NOT (m.sender_id = $2 AND EXISTS (SELECT FROM message_parts p WHERE p.message_id = m.message_id))
			FROM messages m JOIN users u ON u.user_id = m.sender_id LEFT JOIN channels c USING(channel_id)
			CROSS JOIN message_settings WHERE message_id = $1`, id, user).Scan(&m.sender, &m.channel, &m.conversation, &m.topic, &old, &html, &version, &enabled, &anyMessage, &own, &lateEdit, &lateDelete)
		if err != nil {
			return err
		}
		if c.Request.Method == "DELETE" {
			if !anyMessage && !own {
				return zulipapi.Fail("You don't have permission to delete this message")
			}
			if !anyMessage && lateDelete {
				return zulipapi.Fail("The time limit for deleting this message has passed")
			}
			return s.remove(ctx, tx, user, m)
		}
		if in.Mode != "change_one" && in.Mode != "change_later" && in.Mode != "change_all" {
			return zulipapi.Fail("Invalid propagate_mode")
		}
		if in.Channel != nil {
			if m.channel == nil {
				return zulipapi.Fail("Direct messages cannot be moved to channels.")
			}
			if *in.Channel == *m.channel {
				in.Channel = nil
			} else if in.Content != nil {
				return zulipapi.Fail("Cannot change message content while changing channel")
			}
		}
		if in.Topic != nil {
			if m.topic == nil {
				return zulipapi.Fail("Direct messages cannot have topics.")
			}
			topic, err := cleanTopic(*in.Topic)
			if err != nil {
				return err
			}
			if topic == "✔" || topic == "✔ "+EmptyTopic {
				return zulipapi.Fail("General chat cannot be marked as resolved")
			}
			if topic == *m.topic {
				in.Topic = nil
			}
		}
		moving := in.Channel != nil || in.Topic != nil
		if moving && (source == nil || *source != *m.channel) {
			return zulipapi.Fail("Invalid message(s)")
		}
		if !moving && in.Content == nil {
			return zulipapi.Fail("Nothing to change")
		}
		if !moving && in.Mode != "change_one" {
			return zulipapi.Fail("Invalid propagate_mode without topic or channel edit")
		}
		if in.Hash != nil && *in.Hash != fmt.Sprintf("%x", sha256.Sum256([]byte(old))) {
			return &zulipapi.Error{Code: "EXPECTATION_MISMATCH", Message: "'prev_content_sha256' value does not match the expected value.", Data: map[string]any{"field_name": "prev_content_sha256"}}
		}

		out["detached_uploads"] = []any{}
		if in.Content == nil {
			return s.move(ctx, tx, in, user, m, 0)
		}
		var poll bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM submessages WHERE message_id = $1)", id).Scan(&poll); err != nil {
			return err
		}
		if poll {
			return zulipapi.Fail("Widgets cannot be edited.")
		}
		if !enabled {
			return zulipapi.Fail("Your organization has turned off message editing")
		}
		if m.sender != user {
			return zulipapi.Fail("You don't have permission to edit this message")
		}
		if lateEdit {
			return zulipapi.Fail("The time limit for editing this message has passed")
		}
		m.content, err = cleanContent(*in.Content)
		if err != nil {
			return err
		}

		r, err := render(ctx, tx, user, m.content)
		if err != nil {
			return err
		}
		m.html = r.HTML
		if version == 0 || slices.Contains(markup.Unsafe, version) {
			html = AsHTML(old)
			version = markup.Version
		}
		var rev, stamp int64
		err = tx.QueryRow(ctx, `INSERT INTO message_history(message_id, editor, edited, channel_id, topic, content, rendered_content, rendered_content_version)
			VALUES($1, $2, floor(extract(epoch FROM clock_timestamp())), $3, $4, $5, $6, $7) RETURNING revision, edited`, id, user, m.channel, m.topic, old, html, version).Scan(&rev, &stamp)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE messages SET content = $2, rendered_content = $3, rendered_content_version = $4, last_edit_timestamp = $5 WHERE message_id = $1", id, m.content, m.html, markup.Version, stamp)
		if err == nil && !moving {
			err = store.IndexMessage(ctx, tx, id, m.topic, m.html)
		}
		if err == nil {
			parts, _ := ctx.Value(partsKey{}).(Parts)
			err = parts.save(ctx, tx, id, m.sender, m.content)
		}
		if err != nil {
			return err
		}
		// @topic means the writers of the topic that the message goes to.
		place := func(topic *string) error {
			if in.Topic == nil {
				return nil
			}
			_, err := tx.Exec(ctx, "UPDATE messages SET topic = $2 WHERE message_id = $1", id, topic)
			return err
		}
		if in.Topic != nil {
			topic, _ := cleanTopic(*in.Topic)
			if err = place(&topic); err != nil {
				return err
			}
		}
		if err = m.mentions(ctx, tx, r, true); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "SELECT mark_alerts($1)", id); err != nil {
			return err
		}
		if err = place(m.topic); err != nil {
			return err
		}
		if err = previews.Want(ctx, tx, id, r.Links); err != nil {
			return err
		}
		origin := ""
		if s.People.Auth.Origin != nil {
			origin = s.People.Auth.Origin(c.Request)
		}
		out["detached_uploads"], err = s.Files.Replace(ctx, tx, user, id, m.html, origin)
		if err != nil {
			return err
		}
		if moving {
			return s.move(ctx, tx, in, user, m, rev)
		}
		_, err = tx.Exec(ctx, `INSERT INTO events(kind, object_id, about, people) VALUES('update_message', $1, ARRAY[$2::bigint], ARRAY(SELECT audience($1)))`, id, rev)
		return err
	})
	return out, err
}

func (s *Service) remove(ctx context.Context, tx pgx.Tx, user int64, m message) error {
	if err := audit.Record(ctx, tx, user, "api"); err != nil {
		return err
	}
	if _, err := s.Files.Replace(ctx, tx, user, m.id, "", ""); err != nil {
		return err
	}
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO events(kind, object_id, about, note, people)
			SELECT 'delete_message', message_id, CASE WHEN channel_id IS NOT NULL THEN ARRAY[channel_id] END, topic, ARRAY(SELECT audience(message_id)) FROM messages WHERE message_id = $1`, m.id)
	if m.channel != nil {
		batch.Queue(`INSERT INTO events(kind, op, object_id, property, people)
			SELECT 'stream', 'update', $1, 'first_message_id', array_agg(person) FROM audience($2) person
			WHERE EXISTS(SELECT FROM first_messages(person) WHERE message_id = $2) HAVING count(*) > 0`, m.channel, m.id)
		batch.Queue(`UPDATE channel_days SET messages = messages - 1 WHERE channel_id = coalesce((SELECT channel_id FROM message_history WHERE message_id=$2 AND new_channel IS NOT NULL ORDER BY revision LIMIT 1),$1) AND day = (SELECT (sent_at AT TIME ZONE 'UTC')::date FROM messages WHERE message_id = $2)`, m.channel, m.id)
	}
	batch.Queue(`SELECT append_audit('messages', 'messages', 'DELETE',
		jsonb_build_object('id', message_id, 'sender_id', sender_id, 'channel_id', channel_id, 'conversation_id', conversation_id),
		NULL, ARRAY[]::text[], NULL) FROM messages WHERE message_id = $1`, m.id)
	batch.Queue("DELETE FROM messages WHERE message_id = $1", m.id)
	return tx.SendBatch(ctx, batch).Close()
}

func readDeletion(_ context.Context, _ pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	body := map[string]any{"message_type": "private"}
	ids := []int64{c.Object}
	if c.Op == "old" && len(c.About) > 0 { // see delete_old
		ids = c.About[1:]
		if c.About[0] == 0 {
			c.About = nil
		}
	}
	if len(c.About) > 0 {
		topic := c.Note
		if topic == "" && !to.EmptyTopic {
			topic = EmptyTopic
		}
		body["message_type"], body["stream_id"], body["topic"] = "stream", c.About[0], topic
	}
	if to.BulkDeletion {
		body["message_ids"] = ids
		return []map[string]any{body}, nil
	}
	list := []map[string]any{}
	for _, id := range ids {
		one := maps.Clone(body)
		one["message_id"] = id
		list = append(list, one)
	}
	return list, nil
}

func readEdit(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	if len(c.About) > 1 {
		return readMove(ctx, tx, to, c)
	}
	if len(c.About) == 0 {
		return readPreviews(ctx, tx, to, c)
	}
	ids, err := access.Readable(ctx, tx, to.ID, []int64{c.Object})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	mine, err := flags(ctx, tx, to.ID, ids)
	if err != nil {
		return nil, err
	}
	var editor, stamp int64
	var beforeVersion, version int32
	var old, before, text, page string
	var channel *int64
	var name *string
	var shown bool
	// A program that reads late gets the present text at once, never an older one after it.
	err = tx.QueryRow(ctx, `SELECT h.editor, h.edited, h.content, h.rendered_content, m.content, m.rendered_content, h.rendered_content_version, m.rendered_content_version, m.channel_id, c.name,
		(SELECT message_edit_history_visibility_policy = 'all' FROM message_settings)
		FROM message_history h JOIN messages m USING(message_id) LEFT JOIN channels c ON c.channel_id = m.channel_id WHERE h.revision = $1`, c.About[0]).Scan(&editor, &stamp, &old, &before, &text, &page, &beforeVersion, &version, &channel, &name, &shown)
	if err != nil {
		return nil, err
	}
	if beforeVersion == 0 || slices.Contains(markup.Unsafe, beforeVersion) {
		before = AsHTML(old)
	}
	if version == 0 || slices.Contains(markup.Unsafe, version) {
		page = AsHTML(text)
	}
	body := map[string]any{"user_id": editor, "edit_timestamp": stamp, "message_id": c.Object, "message_ids": ids, "content": text, "rendered_content": page, "is_me_message": strings.HasPrefix(text, "/me "), "flags": mine[c.Object], "rendering_only": false}
	parts, err := loadParts(ctx, tx, []int64{c.Object})
	if err != nil {
		return nil, err
	}
	if len(parts) > 0 {
		body["whisperwell_parts"] = parts[c.Object]
	}
	if shown {
		body["orig_content"], body["orig_rendered_content"] = old, before
	}
	if channel != nil {
		body["stream_id"], body["stream_name"] = channel, name
	}
	return []map[string]any{body}, nil
}

// readPreviews says that a message got previews of its links. Nobody changed it.
func readPreviews(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	ids, err := access.Readable(ctx, tx, to.ID, []int64{c.Object})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	mine, err := flags(ctx, tx, to.ID, ids)
	if err != nil {
		return nil, err
	}
	var stamp int64
	var version int32
	var text, page string
	err = tx.QueryRow(ctx, `SELECT floor(extract(epoch FROM clock_timestamp()))::bigint, content, coalesce(rendered_content, ''), coalesce(rendered_content_version, 0)
		FROM messages WHERE message_id = $1`, c.Object).Scan(&stamp, &text, &page, &version)
	if err != nil {
		return nil, err
	}
	if version == 0 || slices.Contains(markup.Unsafe, version) {
		return nil, nil // it's shown as plain text
	}
	return []map[string]any{{"user_id": nil, "edit_timestamp": stamp, "message_id": c.Object, "message_ids": ids, "content": text, "rendered_content": page,
		"flags": mine[c.Object], "rendering_only": true}}, nil
}

func (s *Service) history(c *zulipapi.Call) (any, error) {
	var in struct {
		Empty bool `json:"allow_empty_topic_name"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx, id := c.Request.Context(), c.ID("message_id")
	var list []map[string]any
	err := s.view(ctx, func(tx pgx.Tx) error {
		ids, err := access.Readable(ctx, tx, c.User.ID, []int64{id})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return zulipapi.Fail("Invalid message(s)")
		}
		var policy string
		if err = tx.QueryRow(ctx, "SELECT message_edit_history_visibility_policy FROM message_settings").Scan(&policy); err != nil {
			return err
		}
		if policy == "none" {
			return zulipapi.Fail("Message edit history is disabled in this organization")
		}
		posts, err := fetch(ctx, tx, ids)
		if err != nil {
			return err
		}
		p := posts[0]
		now := p.show(format{Markdown: true, EmptyTopic: in.Empty})
		text, page, topic := p.content, now.Content, now.Topic
		add := func(user, stamp int64) map[string]any {
			row := map[string]any{"topic": topic, "timestamp": stamp, "user_id": user}
			if policy == "all" {
				row["content"], row["rendered_content"] = text, page
			}
			list = append(list, row)
			return row
		}
		if p.history != nil {
			for _, h := range *p.history {
				row := add(h.Editor, h.Timestamp)
				if h.PrevTopic != nil {
					topic = *h.PrevTopic
					if topic == "" && !in.Empty {
						topic = EmptyTopic
					}
					row["prev_topic"] = topic
				}
				if h.Stream != nil {
					row["prev_stream"], row["stream"] = h.PrevStream, h.Stream
				}
				if h.Content != "" {
					row["prev_content"], row["prev_rendered_content"], row["content_html_diff"] = h.Content, h.HTML, htmlDiff(markup.WithoutEmbeds(h.HTML), markup.WithoutEmbeds(page))
					text, page = h.Content, h.HTML
				}
			}
		}
		add(p.sender.id, p.sent)
		slices.Reverse(list)
		return nil
	})
	return map[string]any{"message_history": list}, err
}
