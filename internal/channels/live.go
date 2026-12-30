// Adapted from Zulip: zerver/lib/subscription_info.py, zerver/lib/events.py,
// zerver/actions/streams.py and zerver/actions/channel_folders.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An event is read when it's sent.

package channels

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Live adds the events and the state about channels.
func (s *Service) Live(live *events.Service) {
	live.Kind("stream", readStream)
	live.Kind("subscription", readSubscription)
	live.Kind("channel_folder", readFolder)
	live.Kind("default_streams", readDefaults)
	live.State("subscription", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w events.Wishes, state map[string]any) error {
		lists, err := known(ctx, tx, c.User.ID, w.Archived, w.Subscribers)
		if !w.Unset {
			for _, list := range [][]channel{lists.in, lists.left} {
				for _, one := range list {
					one.usual()
				}
			}
		}
		state["subscriptions"], state["unsubscribed"], state["never_subscribed"] = lists.in, lists.left, lists.never
		return err
	})
	live.State("stream", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w events.Wishes, state map[string]any) (err error) {
		state["streams"], err = listed(ctx, tx, c.User, listing{Public: true, Subscribed: true, ExcludeArchived: !w.Archived})
		return err
	})
	live.State("channel_folders", func(ctx context.Context, tx pgx.Tx, _ *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["channel_folders"], err = foldersIn(ctx, tx, true, nil)
		return err
	})
	live.State("default_streams", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["realm_default_streams"], err = defaults(ctx, tx, c.User.Role == auth.Guest)
		return err
	})
}

// usual gives settings without a value the one that counts then. Nobody can change
// that for all channels yet, so it's what Zulip begins with. Wildcards has none there.
func (s *subscription) usual() {
	off := false
	for _, setting := range []**bool{&s.Desktop, &s.Audible, &s.Push, &s.Email} {
		if *setting == nil {
			*setting = &off
		}
	}
}

// querier is the database, or one state of it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// lists are the channels that someone knows.
type lists struct{ in, left, never []channel }

// known reads the channels that someone knows, also with who is in them.
func known(ctx context.Context, db querier, person int64, archived, everybody bool) (l lists, err error) {
	l = lists{[]channel{}, []channel{}, []channel{}}
	rows, err := db.Query(ctx, "SELECT "+columns+`, s.active, coalesce(s.color, ''), coalesce(s.muted, false), coalesce(s.pinned, false), s.desktop_notifications, s.audible_notifications,
			s.push_notifications, s.email_notifications, s.wildcard_mentions_notify,
			CASE WHEN $3 THEN ARRAY(SELECT user_id `+peopleIn+` ORDER BY user_id) END
		FROM channels c JOIN channels_for($1) f USING (channel_id) LEFT JOIN subscriptions s ON s.channel_id = c.channel_id AND s.user_id = $1 `+oldest+`
		WHERE $2 OR NOT c.archived ORDER BY c.name COLLATE "C"`, person, archived, everybody)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		var one channel
		var active *bool
		var sub subscription
		if err := rows.Scan(append(one.fields(), &active, &sub.Color, &sub.Muted, &sub.Pinned, &sub.Desktop, &sub.Audible, &sub.Push, &sub.Email, &sub.Wildcards, &one.People)...); err != nil {
			return l, err
		}
		sub.InHome = !sub.Muted
		one.complete()
		list := &l.never
		if active != nil {
			one.subscription = &sub
			if list = &l.left; *active {
				list = &l.in
			}
		}
		*list = append(*list, one)
	}
	return l, rows.Err()
}

func defaults(ctx context.Context, db querier, guest bool) ([]int64, error) {
	rows, err := db.Query(ctx, "SELECT channel_id FROM channels WHERE is_default AND NOT $1 ORDER BY channel_id", guest)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// one reads a channel as someone knows it, with their own settings and everyone in it
// if they are in it too. For person 0 it's what is the same for all. Without an
// answer they don't know it.
func one(ctx context.Context, tx pgx.Tx, person, id int64) (*channel, error) {
	var found channel
	var sub subscription
	var inside bool
	var everyone []int64
	err := tx.QueryRow(ctx, "SELECT "+columns+`, coalesce(s.active, false), coalesce(s.color, ''), coalesce(s.muted, false), coalesce(s.pinned, false), s.desktop_notifications, s.audible_notifications,
			s.push_notifications, s.email_notifications, s.wildcard_mentions_notify, CASE WHEN $1 <> 0 THEN ARRAY(SELECT user_id `+peopleIn+` ORDER BY user_id) END
		FROM channels c LEFT JOIN subscriptions s ON s.channel_id = c.channel_id AND s.user_id = $1 `+oldest+`
		WHERE c.channel_id = $2 AND ($1 = 0 OR EXISTS (SELECT FROM channels_for($1) f WHERE f.channel_id = $2))`, person, id).
		Scan(append(found.fields(), &inside, &sub.Color, &sub.Muted, &sub.Pinned, &sub.Desktop, &sub.Audible, &sub.Push, &sub.Email, &sub.Wildcards, &everyone)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	found.complete()
	found.People = &everyone
	if inside {
		sub.InHome = !sub.Muted
		found.subscription = &sub
	}
	return &found, nil
}

// create is the event for someone who doesn't know the channel yet.
func (c *channel) create() map[string]any {
	plain := *c
	plain.subscription, plain.People = nil, nil
	return map[string]any{"op": "create", "streams": []channel{plain}}
}

// roster is who is in it: with their own settings for someone who is, or else only the people.
func (c *channel) roster() map[string]any {
	if c.subscription != nil {
		return map[string]any{"op": "add", "subscriptions": []channel{*c}}
	}
	return peers("peer_add", c.ID, *c.People)
}

func peers(op string, id int64, people []int64) map[string]any {
	return map[string]any{"op": op, "user_ids": people, "stream_ids": []int64{id}}
}

func gone(id int64) map[string]any {
	return map[string]any{"op": "delete", "stream_ids": []int64{id}, "streams": []map[string]int64{{"stream_id": id}}}
}

func readStream(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	if c.Op == "delete" {
		return []map[string]any{gone(c.Object)}, nil
	}
	archived := c.Property == "is_archived"
	if archived && c.Note == "true" && !to.Archived {
		return []map[string]any{gone(c.Object)}, nil
	}
	var person int64
	if to != nil {
		person = to.ID
	}
	now, err := one(ctx, tx, person, c.Object)
	if err != nil || now == nil {
		return nil, err
	}
	switch {
	case c.Op == "create":
		if c.Note == "new" {
			now.Subscribers = 0 // programs add everyone whom they hear of next
		}
		return []map[string]any{now.create()}, nil
	case archived && !to.Archived:
		if now.Archived {
			return nil, nil // once more since then
		}
		// It forgot who is in it, and their settings.
		roster := now.roster()
		roster["type"] = "subscription"
		return []map[string]any{now.create(), roster}, nil
	}
	event := map[string]any{"op": "update", "property": c.Property, "stream_id": c.Object, "name": now.Name}
	switch c.Property {
	case "name":
		event["name"] = c.Note // programs may look for it by its old name
	case "description":
		event["rendered_description"] = now.RenderedDescription
	case "invite_only":
		event["history_public_to_subscribers"], event["is_web_public"] = now.SharedHistory, now.WebPublic
	}
	if archived {
		event["value"] = c.Note == "true"
		return []map[string]any{event}, nil
	}
	data, err := json.Marshal(now)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	event["value"] = fields[c.Property]
	return []map[string]any{event}, nil
}

func readSubscription(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	switch {
	case c.Op == "remove":
		return []map[string]any{{"op": "remove", "subscriptions": []map[string]any{{"name": c.Note, "stream_id": c.Object}}}}, nil
	case c.About != nil:
		return []map[string]any{peers(c.Op, c.Object, c.About)}, nil
	}
	now, err := one(ctx, tx, to.ID, c.Object)
	if err != nil || now == nil {
		return nil, err
	}
	if c.Op == "peer_add" {
		return []map[string]any{peers("peer_add", c.Object, *now.People)}, nil
	}
	if c.Op == "add" {
		// If they have left since then, they still need to know who is in it.
		return []map[string]any{now.roster()}, nil
	}
	if now.subscription == nil {
		return nil, nil
	}
	data, err := json.Marshal(now.subscription)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	return []map[string]any{{"op": "update", "property": c.Property, "value": fields[c.Property], "stream_id": c.Object}}, nil
}

func readFolder(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
	if c.Op == "reorder" {
		rows, err := tx.Query(ctx, "SELECT folder_id FROM channel_folders ORDER BY place, folder_id")
		if err != nil {
			return nil, err
		}
		order, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		return []map[string]any{{"op": "reorder", "order": order}}, err
	}
	all, err := foldersIn(ctx, tx, true, &c.Object)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	now := all[0]
	if c.Op == "add" {
		return []map[string]any{{"op": "add", "channel_folder": now}}, nil
	}
	data := map[string]any{}
	switch c.Property {
	case "name":
		data["name"] = now.Name
	case "description":
		data["description"], data["rendered_description"] = now.Description, now.RenderedDescription
	case "is_archived":
		data["is_archived"] = now.Archived
	}
	return []map[string]any{{"op": "update", "channel_folder_id": c.Object, "data": data}}, nil
}

func readDefaults(ctx context.Context, tx pgx.Tx, to *events.Reader, _ events.Change) ([]map[string]any, error) {
	all, err := defaults(ctx, tx, to != nil && to.Guest)
	return []map[string]any{{"default_streams": all}}, err
}
