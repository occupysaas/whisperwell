// Adapted from Zulip: zerver/lib/events.py, zerver/lib/event_types.py and
// zerver/actions/users.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The names
// of channels in an event are those of when it happened.

package bots

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// defaults are what a bot does when its program doesn't say.
type defaults struct {
	sendsTo, listensTo *string // names of channels
	all                bool
}

// defaultsSQL reads the fields of defaults for the reader $1, and says where from.
// Conditions about the account u can follow. A channel that the reader doesn't know has no
// name: an administrator can choose it, and a bot can come from someone else.
const defaultsSQL = `(SELECT name FROM channels JOIN channels_for($1) USING (channel_id) WHERE channel_id = u.sends_to),
	(SELECT name FROM channels JOIN channels_for($1) USING (channel_id) WHERE channel_id = u.listens_to), u.listens_to_all FROM users u`

func (d *defaults) fields() []any { return []any{&d.sendsTo, &d.listensTo, &d.all} }

// in adds the defaults to an object, in Zulip's format.
func (d *defaults) in(o map[string]any) map[string]any {
	o["default_sending_stream"], o["default_events_register_stream"], o["default_all_public_streams"] = d.sendsTo, d.listensTo, d.all
	return o
}

func defaultsOf(ctx context.Context, q access.Querier, reader, id int64) (d defaults, err error) {
	err = q.QueryRow(ctx, "SELECT "+defaultsSQL+" WHERE u.user_id = $2", reader, id).Scan(d.fields()...)
	return d, err
}

// Live adds the events and the state about bots.
func (s *Service) Live(live *events.Service) {
	live.Kind("realm_bot", func(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		bot := map[string]any{"user_id": c.Object}
		if c.Op == "add" {
			all, err := services(ctx, tx, []int64{c.Object})
			if err != nil {
				return nil, err
			}
			bot["services"] = append([]any{}, all[c.Object]...)
		}
		if c.Note != "" {
			var values map[string]any
			if err := json.Unmarshal([]byte(c.Note), &values); err != nil {
				return nil, err
			}
			for property, value := range values {
				if number, ok := value.(float64); ok && to != nil {
					var name *string
					err := tx.QueryRow(ctx, "SELECT name FROM channels JOIN channels_for($1) USING (channel_id) WHERE channel_id = $2", to.ID, int64(number)).Scan(&name)
					if err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return nil, err
					}
					value = name
				}
				bot[property] = value
			}
		}
		return []map[string]any{{"op": c.Op, "bot": bot}}, nil
	})
	live.State("realm_bot", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		rows, err := tx.Query(ctx, "SELECT u.user_id, "+defaultsSQL+" WHERE u.bot_type IS NOT NULL AND u.server_bot IS NULL AND ($2 OR u.bot_owner_id = $1) ORDER BY u.user_id",
			c.User.ID, c.User.Administrator())
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
			var id int64
			var d defaults
			err := row.Scan(append([]any{&id}, d.fields()...)...)
			return d.in(map[string]any{"user_id": id, "services": []any{}}), err
		})
		if err != nil {
			return err
		}
		ids := make([]int64, len(list))
		for i, one := range list {
			ids[i] = one["user_id"].(int64)
		}
		all, err := services(ctx, tx, ids)
		for i, id := range ids {
			if all[id] != nil {
				list[i]["services"] = all[id]
			}
		}
		state["realm_bots"] = list
		return err
	})
}
