// Adapted from Zulip: zerver/views/reactions.py, zerver/actions/reactions.py and
// zerver/lib/emoji.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: Go and PostgreSQL.

package messages

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type reaction struct {
	User int64  `json:"user_id"`
	Name string `json:"emoji_name"`
	Code string `json:"emoji_code"`
	Kind string `json:"reaction_type"`
}

type votes []reaction

func loadReactions(ctx context.Context, tx pgx.Tx, ids []int64, posts []post) error {
	byID := make(map[int64]*post, len(posts))
	for i := range posts {
		posts[i].reactions = votes{}
		byID[posts[i].id] = &posts[i]
	}
	rows, err := tx.Query(ctx, `SELECT message_id, user_id, emoji_name, emoji_code, reaction_type FROM reactions
		WHERE message_id = ANY($1) ORDER BY reaction_id`, ids)
	if err != nil {
		return err
	}
	var id int64
	var r reaction
	_, err = pgx.ForEachRow(rows, []any{&id, &r.User, &r.Name, &r.Code, &r.Kind}, func() error {
		p := byID[id]
		p.reactions = append(p.reactions, r)
		return nil
	})
	return err
}

func (s *Service) react(c *zulipapi.Call) (any, error) {
	var in struct {
		Name *string `json:"emoji_name"`
		Code *string `json:"emoji_code"`
		Kind *string `json:"reaction_type"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	id, user := c.ID("message_id"), c.User.ID
	add := c.Request.Method == "POST"
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := lockMessage(ctx, tx, c, id, false); err != nil {
			return err
		}
		r := reaction{User: user, Kind: "unicode_emoji"}
		if in.Name != nil {
			r.Name = *in.Name
		}
		if in.Code == nil || add && in.Kind == nil {
			if in.Name == nil {
				return zulipapi.Fail("At least one of the following arguments must be present: emoji_name, emoji_code")
			}
			code, kind, err := emojiData(ctx, tx, r.Name)
			if err != nil {
				return err
			}
			r.Code = code
			if add {
				r.Kind = kind
			}
		}
		if in.Code != nil {
			r.Code = *in.Code
		}
		if in.Kind != nil {
			r.Kind = *in.Kind
		}
		if strings.ContainsRune(r.Code, 0) || strings.ContainsRune(r.Kind, 0) {
			return zulipapi.Fail("Invalid emoji code.")
		}
		op := "add"
		if add {
			if err := r.add(ctx, tx, id); err != nil {
				return err
			}
		} else {
			op = "remove"
			err := tx.QueryRow(ctx, `DELETE FROM reactions WHERE message_id = $1 AND user_id = $2 AND emoji_code = $3 AND reaction_type = $4 RETURNING emoji_name`, id, user, r.Code, r.Kind).Scan(&r.Name)
			if errors.Is(err, pgx.ErrNoRows) {
				return &zulipapi.Error{Code: "REACTION_DOES_NOT_EXIST", Message: "Reaction doesn't exist."}
			}
			if err != nil {
				return err
			}
		}
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO events(kind, op, object_id, note, people)
			VALUES ('reaction', $1, $2, $3, ARRAY(SELECT audience($2)))`, op, id, string(data))
		return err
	})
}

// Hold channel settings and membership steady. Votes on different messages
// can proceed together. Ask about access after any move or deletion finishes.
func lockMessage(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, id int64, changing bool) error {
	batch := &pgx.Batch{}
	batch.Queue("SELECT pg_advisory_xact_lock_shared(hashtext('account administration'))")
	batch.Queue("SELECT channel_id FROM channels WHERE channel_id = (SELECT channel_id FROM messages WHERE message_id = $1) FOR SHARE", id)
	// Edits and deletions also serialize with sends, in number_message order.
	if changing {
		batch.Queue("SELECT pg_advisory_xact_lock(hashtextextended(coalesce('messages of channel ' || channel_id, 'messages of conversation ' || conversation_id), 0)) FROM messages WHERE message_id = $1", id)
	}
	batch.Queue("SELECT message_id FROM messages WHERE message_id = $1 FOR UPDATE", id).QueryRow(func(row pgx.Row) error {
		var locked int64
		err := row.Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return zulipapi.Fail("Invalid message(s)")
		}
		return err
	})
	now := auth.Still(batch, c.User)
	var allowed bool
	batch.Queue(`SELECT EXISTS (SELECT FROM may_read($1, ARRAY[$2::bigint]) AS a(id)
		JOIN messages m ON m.message_id = a.id LEFT JOIN channels c USING (channel_id)
		WHERE c.archived IS NOT TRUE)`, c.User.ID, id).QueryRow(func(row pgx.Row) error { return row.Scan(&allowed) })
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	if !now.OK {
		return c.SignedOut()
	}
	if !allowed {
		return zulipapi.Fail("Invalid message(s)")
	}
	return nil
}

func emojiData(ctx context.Context, tx pgx.Tx, name string) (string, string, error) {
	if strings.ContainsRune(name, 0) {
		return "", "", zulipapi.Fail("Invalid emoji name.")
	}
	var code string
	err := tx.QueryRow(ctx, "SELECT emoji_id::text FROM realm_emoji WHERE name = $1 AND NOT deactivated", name).Scan(&code)
	if !errors.Is(err, pgx.ErrNoRows) {
		return code, "realm_emoji", err
	}
	if name == "zulip" {
		return name, "zulip_extra_emoji", nil
	}
	if code = markup.EmojiCode(name); code != "" {
		return code, "unicode_emoji", nil
	}
	return "", "", zulipapi.Fail("Emoji '" + name + "' does not exist")
}

func (r *reaction) add(ctx context.Context, tx pgx.Tx, id int64) error {
	// An existing vote keeps the first name, even after deactivation.
	var first string
	err := tx.QueryRow(ctx, `SELECT emoji_name FROM reactions WHERE message_id = $1 AND emoji_code = $2 AND reaction_type = $3 LIMIT 1`, id, r.Code, r.Kind).Scan(&first)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := r.validate(ctx, tx); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		r.Name = first
	}
	tag, err := tx.Exec(ctx, `INSERT INTO reactions(message_id, user_id, emoji_name, emoji_code, reaction_type)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, id, r.User, r.Name, r.Code, r.Kind)
	if err == nil && tag.RowsAffected() == 0 {
		return &zulipapi.Error{Code: "REACTION_ALREADY_EXISTS", Message: "Reaction already exists."}
	}
	return err
}

func (r reaction) validate(ctx context.Context, tx pgx.Tx) error {
	switch r.Kind {
	case "realm_emoji":
		id, err := strconv.ParseInt(r.Code, 10, 64)
		if err != nil || strconv.FormatInt(id, 10) != r.Code {
			return zulipapi.Fail("Invalid custom emoji.")
		}
		var name string
		var off bool
		err = tx.QueryRow(ctx, "SELECT name, deactivated FROM realm_emoji WHERE emoji_id = $1", id).Scan(&name, &off)
		if errors.Is(err, pgx.ErrNoRows) {
			return zulipapi.Fail("Invalid custom emoji.")
		}
		if err != nil {
			return err
		}
		if name != r.Name {
			return zulipapi.Fail("Invalid custom emoji name.")
		}
		if off {
			return zulipapi.Fail("This custom emoji has been deactivated.")
		}
	case "unicode_emoji":
		if !markup.KnownEmojiCode(r.Code) {
			return zulipapi.Fail("Invalid emoji code.")
		}
		if markup.EmojiCode(r.Name) != r.Code {
			return zulipapi.Fail("Invalid emoji name.")
		}
	case "zulip_extra_emoji":
		if r.Code != "zulip" {
			return zulipapi.Fail("Invalid emoji code.")
		}
		if r.Name != "zulip" {
			return zulipapi.Fail("Invalid emoji name.")
		}
	default:
		return zulipapi.Fail("Invalid emoji type.")
	}
	return nil
}

func readReaction(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	ids, err := access.Readable(ctx, tx, to.ID, []int64{c.Object})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	body := map[string]any{"op": c.Op, "message_id": c.Object}
	if err := json.Unmarshal([]byte(c.Note), &body); err != nil {
		return nil, err
	}
	return []map[string]any{body}, nil
}
