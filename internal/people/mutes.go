// Adapted from Zulip: zerver/views/muted_users.py and zerver/actions/muted_users.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: private events and reading ranges.

package people

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func mutedUsers(ctx context.Context, tx pgx.Tx, id int64) (json.RawMessage, error) {
	var list json.RawMessage
	err := tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object('id',muted,
'timestamp',floor(extract(epoch FROM since))::bigint) ORDER BY since,muted),'[]')
FROM user_mutes WHERE user_id=$1`, id).Scan(&list)
	return list, err
}

func mutesLive(live *events.Service) {
	live.State("muted_users", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		list, err := mutedUsers(ctx, tx, c.User.ID)
		state["muted_users"] = list
		return err
	})
	live.Kind("muted_users", func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		return []map[string]any{{"muted_users": json.RawMessage(c.Note)}}, nil
	})
}

func (s *Service) mute(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	id := c.ID("muted_user_id")
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if id == u.ID && c.Request.Method == http.MethodPost {
			return zulipapi.Fail("Cannot mute self")
		}
		var found bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM users WHERE user_id=$1)", id).Scan(&found); err != nil {
			return err
		}
		if !found {
			return errNobody
		}
		// A send by this person must fall on one side of the change.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('muting ' || $1::bigint,0))", id); err != nil {
			return err
		}
		if c.Request.Method == http.MethodPost {
			tag, err := tx.Exec(ctx, "INSERT INTO user_mutes(user_id,muted) VALUES ($1,$2) ON CONFLICT DO NOTHING", u.ID, id)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return zulipapi.Fail("User already muted")
			}
			if _, err = tx.Exec(ctx, `SELECT mark_read($1,ARRAY(SELECT message_id FROM unread_messages($1,0,NULL)
JOIN messages USING(message_id) WHERE sender_id=$2))`, u.ID, id); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, "DELETE FROM user_mutes WHERE user_id=$1 AND muted=$2", u.ID, id)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return zulipapi.Fail("User is not muted")
			}
		}
		list, err := mutedUsers(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO events(kind,people,note) VALUES ('muted_users',ARRAY[$1::bigint],$2)", u.ID, string(list))
		return err
	})
}
