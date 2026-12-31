// Adapted from Zulip: zerver/views/presence.py, zerver/lib/user_status.py and
// zerver/actions/user_status.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: Go and PostgreSQL.

package people

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/emoji"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const longestStatus = 60

// statuses reads what people say they are doing, of whom the reader may see that they are
// online, or of one of them. Someone without a status isn't in it. Away is an old name for not showing when one is online.
func statuses(ctx context.Context, db querier, reader int64, only *int64) (map[string]map[string]any, error) {
	rows, err := db.Query(ctx, `SELECT u.user_id, coalesce(u.settings->>'presence_enabled' = 'false', false), coalesce(s.text, ''),
		coalesce(s.emoji_name, ''), coalesce(s.emoji_code, ''), coalesce(s.emoji_kind, '')
		FROM users u LEFT JOIN user_statuses s USING (user_id) WHERE u.active AND u.bot_type IS NULL
		AND (s.user_id IS NOT NULL OR u.settings->>'presence_enabled' = 'false') AND ($2::bigint IS NULL OR u.user_id = $2) AND `+visiblePresence, reader, only)
	if err != nil {
		return nil, err
	}
	all := map[string]map[string]any{}
	var id int64
	var away bool
	var text, name, code, kind string
	_, err = pgx.ForEachRow(rows, []any{&id, &away, &text, &name, &code, &kind}, func() error {
		one := map[string]any{}
		if away {
			one["away"] = true
		}
		if text != "" {
			one["status_text"] = text
		}
		if name != "" {
			one["emoji_name"], one["emoji_code"], one["reaction_type"] = name, code, kind
		}
		all[fmt.Sprint(id)] = one
		return nil
	})
	return all, err
}

func statusesLive(live *events.Service) {
	live.State("user_status", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["user_status"], err = statuses(ctx, tx, c.User.ID, nil)
		return err
	})
	// The event has only what was asked for, so it can't be read from the table.
	live.Kind("user_status", func(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		var visible bool
		err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users u WHERE u.user_id = $2 AND "+visiblePresence+")", to.ID, c.Object).Scan(&visible)
		if err != nil || !visible {
			return nil, err
		}
		one := map[string]any{"user_id": c.Object}
		return []map[string]any{one}, json.Unmarshal([]byte(c.Note), &one)
	})
}

func (s *Service) getStatus(c *zulipapi.Call) (any, error) {
	ctx, id := c.Request.Context(), c.ID("user_id")
	var active, visible bool
	err := s.DB.QueryRow(ctx, "SELECT u.active, "+visiblePresence+" FROM users u WHERE u.user_id = $2 AND u.bot_type IS NULL AND u.server_bot IS NULL", c.User.ID, id).Scan(&active, &visible)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && active && !visible:
		return nil, errNobody
	case err != nil:
		return nil, err
	case !active:
		return nil, errDeactivated
	}
	all, err := statuses(ctx, s.DB, c.User.ID, &id)
	one := all[fmt.Sprint(id)]
	if one == nil {
		one = map[string]any{}
	}
	return map[string]any{"status": one}, err
}

// setStatus changes the status of the caller, or of the person in the address.
func (s *Service) setStatus(c *zulipapi.Call, other bool) (any, error) {
	var in struct {
		Text *string `json:"status_text"`
		Away *bool   `json:"away"`
		Name *string `json:"emoji_name"`
		Code *string `json:"emoji_code"`
		Kind *string `json:"reaction_type"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if !other && c.User.BotType != 0 {
		return nil, zulipapi.Fail("This endpoint does not accept bot requests.")
	}
	if in.Text != nil {
		text := strings.TrimSpace(*in.Text)
		if utf8.RuneCountInString(text) > longestStatus {
			return nil, zulipapi.Fail(fmt.Sprintf("status_text is too long (limit: %d characters)", longestStatus))
		}
		if strings.ContainsRune(text, 0) {
			return nil, zulipapi.Fail("status_text is not valid")
		}
		in.Text = &text
	}
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		id := u.ID
		if other {
			id = c.ID("user_id")
			if id != u.ID || u.BotType != 0 {
				if _, err := find(ctx, tx, u, byID(c), false, false); err != nil {
					return err
				}
			}
		}
		if in.Text == nil && in.Away == nil && in.Name == nil {
			return zulipapi.Fail("Client did not pass any new values.")
		}
		if in.Name == nil && (in.Code != nil && *in.Code != "" || in.Kind != nil && *in.Kind != "") {
			return zulipapi.Fail("Client must pass emoji_name if they pass either emoji_code or reaction_type.")
		}
		told := map[string]any{}
		if in.Away != nil {
			if err := saveSettings(ctx, tx, []int64{id}, map[string]any{"presence_enabled": !*in.Away}, false, false); err != nil {
				return err
			}
			told["away"] = *in.Away
		}
		if in.Text != nil {
			told["status_text"] = *in.Text
		}
		var code, kind string
		if in.Name != nil {
			var err error
			if code, kind, err = statusEmoji(ctx, tx, *in.Name, in.Code, in.Kind); err != nil {
				return err
			}
			told["emoji_name"], told["emoji_code"], told["reaction_type"] = *in.Name, code, kind
		}
		if in.Text != nil || in.Name != nil {
			// What stays the same comes from the row before. Without a text and an emoji there is no row.
			_, err := tx.Exec(ctx, `WITH old AS (SELECT * FROM user_statuses WHERE user_id = $1),
				new AS (SELECT coalesce($2, (SELECT text FROM old), '') AS text,
					CASE WHEN $3::text IS NULL THEN coalesce((SELECT emoji_name FROM old), '') ELSE $3 END AS name,
					CASE WHEN $3::text IS NULL THEN coalesce((SELECT emoji_code FROM old), '') ELSE $4 END AS code,
					CASE WHEN $3::text IS NULL THEN coalesce((SELECT emoji_kind FROM old), 'unicode_emoji') ELSE $5 END AS kind),
				gone AS (DELETE FROM user_statuses USING new WHERE user_id = $1 AND new.text = '' AND new.name = '')
				INSERT INTO user_statuses (user_id, text, emoji_name, emoji_code, emoji_kind)
				SELECT $1, text, name, code, kind FROM new WHERE text <> '' OR name <> ''
				ON CONFLICT (user_id) DO UPDATE SET text = excluded.text, emoji_name = excluded.emoji_name,
					emoji_code = excluded.emoji_code, emoji_kind = excluded.emoji_kind`, id, in.Text, in.Name, code, kind)
			if err != nil {
				return err
			}
		}
		note, err := json.Marshal(told)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT tell_everyone('user_status', 'update', $1, NULL, $2)", id, string(note))
		return err
	})
}

func statusEmoji(ctx context.Context, tx pgx.Tx, name string, asked, kindAsked *string) (code, kind string, err error) {
	if name == "" {
		return "", "unicode_emoji", nil
	}
	if asked == nil || kindAsked == nil {
		if code, kind, err = emoji.Find(ctx, tx, name); err != nil {
			return "", "", err
		}
	}
	if asked != nil {
		code = *asked
	}
	if kindAsked != nil {
		kind = *kindAsked
	}
	return code, kind, emoji.Check(ctx, tx, name, code, kind)
}
