package exports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/files"
)

// Zulip's flags have places in one number.
const (
	seen       = 1 << 0
	historical = 1 << 10
)

var flagBits = map[string]int64{"starred": 1 << 1, "collapsed": 1 << 2, "mentioned": 1 << 3, "stream_wildcard_mentioned": 1 << 4,
	"topic_wildcard_mentioned": 1 << 5, "group_mentioned": 1 << 6, "has_alert_word": 1 << 9}

// earlier are the versions of a message, the newest first. What was in a channel that isn't
// in the export stays out. In the app, administrators can't see more than others of what the
// organization hides, so an export from there can't have it either.
func (e *Export) earlier(ctx context.Context) (string, error) {
	var policy string
	if err := e.tx.QueryRow(ctx, "SELECT message_edit_history_visibility_policy FROM message_settings").Scan(&policy); err != nil {
		return "", err
	}
	content, which := "h.changed_content", "true"
	if e.Kind != Full && policy != "all" {
		content, which = "false", "(h.new_channel IS NOT NULL OR h.new_topic IS NOT NULL)"
		if policy != "moves" {
			which = "false"
		}
	}
	return `(SELECT jsonb_agg(jsonb_build_object('user_id', h.editor, 'timestamp', h.edited)
			|| CASE WHEN ` + content + ` THEN jsonb_build_object('prev_content', h.content, 'prev_rendered_content', h.rendered_content) ELSE '{}' END
			|| CASE WHEN h.new_topic IS NOT NULL THEN jsonb_build_object('prev_topic', h.topic, 'topic', h.new_topic) ELSE '{}' END
			|| CASE WHEN h.new_channel IS NOT NULL THEN jsonb_build_object('prev_stream', h.channel_id, 'stream', h.new_channel) ELSE '{}' END ORDER BY h.revision DESC)::text
		FROM message_history h WHERE h.message_id = m.message_id AND ` + which + ` AND h.revision > coalesce((SELECT max(o.revision) FROM message_history o
			WHERE o.message_id = m.message_id AND o.channel_id IS NOT NULL AND o.channel_id NOT IN (SELECT channel_id FROM x_channels)), 0))`, nil
}

func (e *Export) messages(ctx context.Context) error {
	earlier, err := e.earlier(ctx)
	if err != nil {
		return err
	}
	last := int64(0)
	for n := 1; ; n++ {
		rows, err := e.tx.Query(ctx, "SELECT message_id FROM x_messages WHERE message_id > $1 ORDER BY 1 LIMIT $2", last, batch)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		last = ids[len(ids)-1]
		err = e.small(ctx, fmt.Sprintf("messages-%06d", n), func(t *tables) {
			t.add("zerver_message", `SELECT jsonb_build_object('id', m.message_id, 'realm', 1, 'sender', m.sender_id, 'type', CASE WHEN m.resolution_notice THEN 2 ELSE 1 END,
				'recipient', coalesce(m.channel_id * 2, m.conversation_id * 2 + 1), 'subject', coalesce(m.topic, ''), 'content', m.content, 'rendered_content', m.rendered_content,
				'date_sent', extract(epoch FROM m.sent_at), 'sending_client', p.id, 'last_edit_time', m.last_edit_timestamp, 'edit_history', `+earlier+`)::text
				FROM messages m JOIN x_programs p ON p.client = m.client WHERE m.message_id = ANY ($1) ORDER BY m.message_id`, ids)
			e.notes(t, ids)
		})
		if err != nil {
			return err
		}
	}
}

// notes are what those who agreed have of each message: that they got it, whether they read
// it, and their flags.
func (e *Export) notes(t *tables, ids []int64) {
	const name = "zerver_usermessage"
	t.begin(name)
	if t.err != nil {
		return
	}
	rows, err := t.tx.Query(t.ctx, `WITH m AS MATERIALIZED (
			SELECT m.message_id, m.arrival, m.channel_id, m.conversation_id, coalesce(m.channel_id * 2, m.conversation_id * 2 + 1) AS place, coalesce(c.private AND NOT c.shared_history, false) AS closed
			FROM messages m LEFT JOIN channels c USING (channel_id) WHERE m.message_id = ANY ($1)
		), noted AS (
			SELECT t.user_id, m.message_id, true AS got FROM m JOIN channel_times t ON t.channel_id = m.channel_id AND m.arrival > t.after AND m.arrival <= coalesce(t.until, m.arrival)
			UNION ALL SELECT p.user_id, m.message_id, true FROM m JOIN conversation_people p USING (conversation_id)
			UNION ALL SELECT f.user_id, m.message_id, false FROM m JOIN message_flags f USING (message_id) WHERE NOT m.closed
			UNION ALL SELECT s.user_id, m.message_id, false FROM m JOIN subscriptions s ON s.channel_id = m.channel_id AND s.active
				LEFT JOIN accounts_off o ON o.user_id = s.user_id WHERE NOT m.closed AND m.message_id <= coalesce(o.newest, m.message_id)
				AND NOT EXISTS (SELECT FROM read_ranges r WHERE r.user_id = s.user_id AND r.place = m.place AND r.first <= m.message_id AND r.last >= m.message_id)
		), one AS (SELECT user_id, message_id, bool_or(got) AS got FROM noted JOIN x_agreed USING (user_id) GROUP BY 1, 2)
		SELECT o.user_id, o.message_id, o.got, EXISTS (SELECT FROM read_ranges r WHERE r.user_id = o.user_id AND r.place = m.place AND r.first <= m.message_id AND r.last >= m.message_id), f.flags
		FROM one o JOIN m USING (message_id) LEFT JOIN message_flags f ON f.user_id = o.user_id AND f.message_id = o.message_id ORDER BY o.message_id, o.user_id`, ids)
	if err != nil {
		t.err = err
		return
	}
	var person, message int64
	var got, read bool
	var names []string
	number := ids[0] << 20 // no two files have the same ones
	_, err = pgx.ForEachRow(rows, []any{&person, &message, &got, &read, &names}, func() error {
		flags := int64(0)
		for _, n := range names {
			flags |= flagBits[n]
		}
		if !got {
			flags |= historical
		}
		if read {
			flags |= seen
		}
		number++
		t.row(name, fmt.Sprintf(`{"id":%d,"user_profile":%d,"message":%d,"flags_mask":%d}`, number, person, message, flags))
		return t.err
	})
	t.err = errors.Join(t.err, err)
	t.write("]")
}

// attachments are the files that messages name. The whole export also has those that none does.
func (e *Export) attachments(ctx context.Context) error {
	const which = `files f CROSS JOIN LATERAL (SELECT coalesce(jsonb_agg(message_id ORDER BY message_id), '[]') AS ids FROM message_files JOIN x_messages USING (message_id) WHERE file_id = f.id) x
		WHERE f.path IS NOT NULL AND f.created_at IS NOT NULL AND ($1 OR x.ids <> '[]')`
	err := e.large(ctx, "attachment", func(t *tables) {
		t.add("zerver_attachment", `SELECT jsonb_build_object('id', f.id, 'realm', 1, 'owner', f.uploaded_by, 'file_name', f.name, 'path_id', f.path, 'content_type', f.mime_type, 'size', f.size,
			'create_time', extract(epoch FROM f.created_at), 'messages', x.ids, 'scheduled_messages', '[]'::jsonb, 'is_web_public', false)::text FROM `+which+` ORDER BY f.id`, e.Kind == Full)
	})
	if err != nil {
		return err
	}
	rows, err := e.tx.Query(ctx, "SELECT f.id, f.path, f.uploaded_by, f.size FROM "+which+" ORDER BY f.id", e.Kind == Full)
	if err != nil {
		return err
	}
	type upload struct {
		id    int64
		path  string
		owner int64
		size  int64
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (u upload, err error) {
		err = row.Scan(&u.id, &u.path, &u.owner, &u.size)
		return u, err
	})
	if err != nil {
		return err
	}
	records := []map[string]any{}
	for _, u := range all {
		f, err := e.Files.Open(ctx, u.id)
		if errors.Is(err, files.ErrMissing) {
			continue // deleted since this began
		}
		if err != nil {
			return err
		}
		if err := e.file("uploads/"+u.path, f.Size); err != nil {
			return err
		}
		if _, err := io.Copy(e.out, f); err != nil {
			return fmt.Errorf("export the file %d: %w", u.id, err)
		}
		records = append(records, map[string]any{"realm_id": realm, "user_profile_id": u.owner, "path": u.path, "s3_path": u.path, "size": u.size})
	}
	e.stats["uploads_records"] = len(records)
	return e.json("uploads/records.json", records)
}

// images writes a folder of pictures, where the query has a record, its path and the picture.
func (e *Export) images(ctx context.Context, folder, sql string) error {
	rows, err := e.tx.Query(ctx, sql)
	if err != nil {
		return err
	}
	records := []json.RawMessage{}
	var record, path string
	var picture []byte
	_, err = pgx.ForEachRow(rows, []any{&record, &path, &picture}, func() error {
		records = append(records, json.RawMessage(record))
		return e.bytes(folder+"/"+path, picture)
	})
	if err != nil {
		return err
	}
	e.stats[folder+"_records"] = len(records)
	return e.json(folder+"/records.json", records)
}

func (e *Export) pictures(ctx context.Context) error {
	return e.images(ctx, "avatars", `SELECT jsonb_build_object('realm_id', 1, 'user_profile_id', user_id, 'avatar_version', picture_version, 'path', path, 's3_path', path, 'size', length(medium))::text, path, medium
		FROM (SELECT user_id, picture_version, medium, '1/' || user_id || '.png.original' AS path FROM user_pictures JOIN users USING (user_id)) x ORDER BY user_id`)
}

func (e *Export) emoji(ctx context.Context) error {
	return e.images(ctx, "emoji", `SELECT jsonb_build_object('realm_id', 1, 'author', author_id, 'path', path, 's3_path', path, 'file_name', file, 'name', name, 'deactivated', deactivated)::text, path, picture
		FROM (SELECT emoji_id, author_id, name, deactivated, picture, `+emojiFile+` AS file, '1/emoji/images/' || `+emojiFile+` || '.original' AS path FROM realm_emoji) x ORDER BY emoji_id`)
}
