// Adapted from Zulip: zerver/lib/drafts.py and zerver/views/drafts.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, and a person can have only so many.

package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// MostDrafts is how many drafts a person can have here.
const MostDrafts = 1000

var errNoDraft = &zulipapi.Error{Status: http.StatusNotFound, Code: "BAD_REQUEST", Message: "Draft does not exist"}

// draft is a message that someone began to write.
type draft struct {
	Type      string
	To        []int64
	Topic     string
	Content   string
	Timestamp *float64

	channel *int64
	people  []int64
	edited  float64
}

// readDraft reads one from a request. at is its place there, for the refusal.
func readDraft(at string, raw json.RawMessage) (d draft, err error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return d, zulipapi.Fail(at + " is not a dict")
	}
	for _, f := range []struct {
		name, kind string
		into       any
	}{{"type", "a string", &d.Type}, {"to", "a list", &d.To}, {"topic", "a string", &d.Topic}, {"content", "a string", &d.Content}, {"timestamp", "a number", &d.Timestamp}} {
		place := at + `["` + f.name + `"]`
		value, ok := fields[f.name]
		delete(fields, f.name)
		switch {
		case !ok && f.name == "timestamp":
		case !ok:
			return d, zulipapi.Fail(place + " field is missing: Field required")
		case json.Unmarshal(value, f.into) != nil || f.name != "timestamp" && string(value) == "null":
			return d, zulipapi.Fail(place + " is not " + f.kind)
		case f.name == "type" && !slices.Contains([]string{"", "stream", "private"}, d.Type):
			return d, zulipapi.Fail("Invalid " + place)
		case f.name == "content" && strings.TrimSpace(d.Content) == "":
			return d, zulipapi.Fail(place + " cannot be blank")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		return d, zulipapi.Fail(fmt.Sprintf(`Argument "%s" at %s["%s"] is unexpected`, name, at, name))
	}
	return d, nil
}

// clean checks it, and sets what is saved.
func (d *draft) clean(ctx context.Context, tx pgx.Tx, me int64) error {
	var err error
	if d.Content, err = cleanContent(d.Content); err != nil {
		return err
	}
	d.edited = float64(time.Now().UnixMicro()) / 1e6
	if d.Timestamp != nil {
		d.edited = math.Round(*d.Timestamp*1e6) / 1e6
	}
	if d.edited < 0 {
		return zulipapi.Fail("Timestamp must not be negative.")
	}
	if d.edited > lastTime {
		return zulipapi.Fail("Timestamp is too far in the future.")
	}
	topic := d.Topic
	d.Topic, d.channel, d.people = "", nil, nil
	switch {
	case d.Type == "stream":
		if strings.ContainsRune(topic, 0) {
			return zulipapi.Fail("Topic must not contain null bytes")
		}
		d.Topic = markup.Cut(topic, MaxTopic, "...")
		if len(d.To) != 1 {
			return zulipapi.Fail("Must specify exactly 1 channel ID for channel messages")
		}
		var known bool
		err := tx.QueryRow(ctx, "SELECT why_not_send($1, channel_id, '') <> 'unknown' FROM channels WHERE channel_id = $2", me, d.To[0]).Scan(&known)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !known {
			return zulipapi.Fail("Invalid channel ID")
		}
		d.channel = &d.To[0]
		return err
	case d.Type == "private" && len(d.To) > 0:
		if len(d.To) > maxPeople {
			return zulipapi.Fail(fmt.Sprintf("A message can go to at most %d people at once.", maxPeople))
		}
		var missing *int64
		if err := tx.QueryRow(ctx, "SELECT (SELECT id FROM unnest($1::bigint[]) WITH ORDINALITY AS t(id, n) WHERE NOT EXISTS (SELECT FROM users WHERE user_id = id) ORDER BY n LIMIT 1)", d.To).Scan(&missing); err != nil {
			return err
		}
		if missing != nil {
			return zulipapi.Fail(fmt.Sprintf("Invalid user ID %d", *missing))
		}
		all := slices.Clone(d.To)
		slices.Sort(all)
		d.people = slices.DeleteFunc(slices.Compact(all), func(id int64) bool { return id == me })
		if len(d.people) == 0 {
			d.people = []int64{me}
		}
	}
	return nil
}

// draftsOf lists the drafts of someone, or only those with ids.
func draftsOf(ctx context.Context, tx pgx.Tx, person int64, ids []int64) ([]map[string]any, error) {
	rows, err := tx.Query(ctx, `SELECT draft_id, channel_id, people, topic, content, edited FROM drafts
		WHERE ($1::bigint = 0 OR user_id = $1) AND ($2::bigint[] IS NULL OR draft_id = ANY($2)) ORDER BY CASE WHEN $2 IS NULL THEN edited END, draft_id`, person, ids)
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	var id int64
	var d draft
	_, err = pgx.ForEachRow(rows, []any{&id, &d.channel, &d.people, &d.Topic, &d.Content, &d.edited}, func() error {
		kind, to := "", []int64{}
		if d.channel != nil {
			kind, to = "stream", []int64{*d.channel}
		} else if d.people != nil {
			kind, to = "private", slices.Clone(d.people)
		}
		list = append(list, map[string]any{"id": id, "type": kind, "to": to, "topic": d.Topic, "content": d.Content, "timestamp": int64(d.edited)})
		return nil
	})
	return list, err
}

var errNoDrafts = zulipapi.Fail("User has disabled synchronizing drafts.")

// wantsDrafts says whether someone keeps drafts on the server.
func wantsDrafts(ctx context.Context, tx pgx.Tx, person int64) (yes bool, err error) {
	err = tx.QueryRow(ctx, "SELECT coalesce((settings->>'enable_drafts_synchronization')::boolean, true) FROM users WHERE user_id = $1", person).Scan(&yes)
	return yes, err
}

// mayDraft also makes this person's other changes wait, so that nobody gets past
// the limit, or saves one while turning them off.
func mayDraft(ctx context.Context, tx pgx.Tx, person int64) error {
	if _, err := tx.Exec(ctx, "SELECT FROM users WHERE user_id = $1 FOR NO KEY UPDATE", person); err != nil {
		return err
	}
	yes, err := wantsDrafts(ctx, tx, person)
	if err == nil && !yes {
		return errNoDrafts
	}
	return err
}

func (s *Service) listDrafts(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	var list []map[string]any
	err := s.view(ctx, func(tx pgx.Tx) (err error) {
		if yes, err := wantsDrafts(ctx, tx, c.User.ID); err != nil {
			return err
		} else if !yes {
			return errNoDrafts
		}
		list, err = draftsOf(ctx, tx, c.User.ID, nil)
		return err
	})
	return map[string]any{"count": len(list), "drafts": list}, err
}

func (s *Service) addDrafts(c *zulipapi.Call) (any, error) {
	var in struct {
		Drafts []json.RawMessage `json:"drafts"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	drafts := []draft{}
	for i, raw := range in.Drafts {
		d, err := readDraft(fmt.Sprintf("drafts[%d]", i), raw)
		if err != nil {
			return nil, err
		}
		drafts = append(drafts, d)
	}
	ctx, me := c.Request.Context(), c.User.ID
	ids := []int64{}
	err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		ids = ids[:0]
		if err := mayDraft(ctx, tx, me); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM drafts WHERE user_id = $1", me).Scan(&count); err != nil {
			return err
		}
		if count+len(drafts) > MostDrafts {
			return zulipapi.Fail(fmt.Sprintf("You can have at most %d drafts.", MostDrafts))
		}
		for _, d := range drafts { // a copy, as another try begins anew
			if err := d.clean(ctx, tx, me); err != nil {
				return err
			}
			var id int64
			if err := tx.QueryRow(ctx, "INSERT INTO drafts (user_id, channel_id, people, topic, content, edited) VALUES ($1, $2, $3, $4, $5, $6) RETURNING draft_id",
				me, d.channel, d.people, d.Topic, d.Content, d.edited).Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			return nil
		}
		_, err := tx.Exec(ctx, "INSERT INTO events (kind, op, object_id, about, people) VALUES ('drafts', 'add', $1, $2, ARRAY[$1::bigint])", me, ids)
		return err
	})
	return map[string]any{"ids": ids}, err
}

func (s *Service) changeDraft(c *zulipapi.Call) (any, error) {
	var in struct {
		Draft json.RawMessage `json:"draft"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	sent, err := readDraft("draft", in.Draft)
	if err != nil {
		return nil, err
	}
	ctx, me, id := c.Request.Context(), c.User.ID, c.ID("draft_id")
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := mayDraft(ctx, tx, me); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, "SELECT draft_id FROM drafts WHERE draft_id = $1 AND user_id = $2 FOR UPDATE", id, me).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoDraft
		}
		if err != nil {
			return err
		}
		d := sent
		if err := d.clean(ctx, tx, me); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE drafts SET channel_id = $2, people = $3, topic = $4, content = $5, edited = $6 WHERE draft_id = $1", id, d.channel, d.people, d.Topic, d.Content, d.edited); err != nil {
			return err
		}
		return noteDraft(ctx, tx, "update", id, me)
	})
}

func (s *Service) deleteDraft(c *zulipapi.Call) (any, error) {
	ctx, me, id := c.Request.Context(), c.User.ID, c.ID("draft_id")
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := mayDraft(ctx, tx, me); err != nil {
			return err
		}
		done, err := tx.Exec(ctx, "DELETE FROM drafts WHERE draft_id = $1 AND user_id = $2", id, me)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return errNoDraft
		}
		return noteDraft(ctx, tx, "remove", id, me)
	})
}

func noteDraft(ctx context.Context, tx pgx.Tx, op string, id, person int64) error {
	_, err := tx.Exec(ctx, "INSERT INTO events (kind, op, object_id, people) VALUES ('drafts', $1, $2, ARRAY[$3::bigint])", op, id, person)
	return err
}

func liveDrafts(live *events.Service) {
	live.State("drafts", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		state["drafts"] = []any{}
		if yes, err := wantsDrafts(ctx, tx, c.User.ID); err != nil || !yes {
			return err
		}
		list, err := draftsOf(ctx, tx, c.User.ID, nil)
		slices.Reverse(list) // here the newest is first
		state["drafts"] = list
		return err
	})
	live.Kind("drafts", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		if c.Op == "remove" {
			return []map[string]any{{"op": "remove", "draft_id": c.Object}}, nil
		}
		ids := c.About
		if c.Op == "update" {
			ids = []int64{c.Object}
		}
		list, err := draftsOf(ctx, tx, 0, ids)
		if err != nil || len(list) == 0 { // all are deleted, and other events say so
			return nil, err
		}
		if c.Op == "add" {
			return []map[string]any{{"op": "add", "drafts": list}}, nil
		}
		return []map[string]any{{"op": "update", "draft": list[0]}}, nil
	})
}
