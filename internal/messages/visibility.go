// Adapted from Zulip: zerver/views/user_topics.py, zerver/lib/user_topics.py and
// zerver/lib/message.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Nobody learns whether a channel exists.

package messages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// What someone can set for a topic.
const (
	inherit = iota // as the channel is
	muted
	unmuted
	followed
)

// Conditions for a message m of person $1. The database loads each set once, instead of
// looking for every message. In a conversation both sides are null, which counts as no.
const (
	inTopics        = "coalesce((m.channel_id, lower(m.topic)) IN (SELECT t.channel_id, lower(t.topic) FROM user_topics t WHERE t.user_id = $1 AND t.policy "
	inMutedTopic    = inTopics + "= 1), false)"
	inFollowedTopic = inTopics + "= 3), false)"
	inMutedChannel  = "(coalesce(m.channel_id IN (SELECT s.channel_id FROM subscriptions s WHERE s.user_id = $1 AND s.active AND s.muted), false) AND NOT " + inTopics + "> 1), false))"

	// silentRange and loudRange say that nothing in a range r can be loud, or silent.
	silentRange = `(r.channel_id IN (SELECT s.channel_id FROM subscriptions s WHERE s.user_id = $1 AND s.active AND s.muted)
		AND r.channel_id NOT IN (SELECT t.channel_id FROM user_topics t WHERE t.user_id = $1 AND t.policy > 1))`
	loudRange = `(r.channel_id IS NULL OR r.channel_id NOT IN (SELECT s.channel_id FROM subscriptions s WHERE s.user_id = $1 AND s.active AND s.muted
		UNION ALL SELECT t.channel_id FROM user_topics t WHERE t.user_id = $1 AND t.policy = 1))`
)

func (s *Service) setTopic(c *zulipapi.Call) (any, error) {
	var in struct {
		Channel int64  `json:"stream_id"`
		Topic   string `json:"topic"`
		Policy  int    `json:"visibility_policy"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Policy < inherit || in.Policy > followed {
		return nil, zulipapi.Fail("Invalid visibility_policy: Value error, Not in the list of possible values")
	}
	return s.setVisibility(c, channelName{id: in.Channel}, in.Topic, in.Policy, "Invalid channel ID")
}

func (s *Service) muteTopic(c *zulipapi.Call) (any, error) {
	var in struct {
		Channel *int64  `json:"stream_id"`
		Name    *string `json:"stream"`
		Topic   string  `json:"topic"`
		Op      string  `json:"op"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	var to channelName
	wrong := "Invalid channel ID"
	switch {
	case in.Channel == nil && in.Name == nil:
		return nil, zulipapi.Fail("Missing 'stream_id' argument")
	case in.Channel != nil && in.Name != nil:
		const both = "stream_id, stream"
		return nil, &zulipapi.Error{Code: "BAD_REQUEST", Message: "Unsupported parameter combination: " + both, Data: map[string]any{"parameters": both}}
	case in.Channel != nil:
		to.id = *in.Channel
	default:
		to.name = *in.Name
		wrong = "Invalid channel name '" + to.name + "'"
	}
	if in.Op == "remove" {
		return s.setVisibility(c, to, in.Topic, inherit, "Topic is not muted")
	}
	return s.setVisibility(c, to, in.Topic, muted, wrong)
}

func (s *Service) setVisibility(c *zulipapi.Call, to channelName, topic string, policy int, wrong string) (any, error) {
	if utf8.RuneCountInString(topic) > MaxTopic {
		return nil, zulipapi.Fail(fmt.Sprintf("topic is too long (limit: %d characters)", MaxTopic))
	}
	topic = strings.ReplaceAll(topic, "\x00", "\uFFFD") // no topic has it
	if topic == EmptyTopic {
		topic = ""
	}
	ctx := c.Request.Context()
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var id int64
		var open, had bool
		// Whoever left a channel can still take back what they set there, but only by its
		// number. By name, they could try out what it's called now.
		err := tx.QueryRow(ctx, `SELECT c.channel_id, coalesce(f.can_open, false) AND NOT c.archived,
				f.channel_id IS NOT NULL OR NOT $4 AND EXISTS (SELECT FROM user_topics t WHERE t.user_id = $1 AND t.channel_id = c.channel_id)
			FROM channels c LEFT JOIN channels_for($1) f USING (channel_id) WHERE CASE WHEN $4 THEN lower(c.name) = lower($3) ELSE c.channel_id = $2 END`,
			c.User.ID, to.id, strings.ReplaceAll(to.name, "\x00", "\uFFFD"), to.name != "").Scan(&id, &open, &had)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (policy != inherit && !open || !had) {
			return zulipapi.Fail(wrong)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT set_topic($1, $2, $3, $4)", c.User.ID, id, topic, policy)
		return err
	})
}

// mutedTopics is a list for old programs: names of channels, topics and times. It leaves
// out channels that someone doesn't know any more.
func mutedTopics(ctx context.Context, tx pgx.Tx, person int64) ([][]any, error) {
	rows, err := tx.Query(ctx, `SELECT c.name, t.topic, extract(epoch FROM t.updated_at)::bigint FROM user_topics t JOIN channels c USING (channel_id) JOIN channels_for($1) f USING (channel_id)
		WHERE t.user_id = $1 AND t.policy = 1 AND NOT c.archived ORDER BY t.updated_at, t.channel_id, t.topic`, person)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([][]any{}, rows, func(row pgx.CollectableRow) ([]any, error) {
		var name, topic string
		var at int64
		err := row.Scan(&name, &topic, &at)
		return []any{name, topic, at}, err
	})
}

// topicSetting is what someone set for a topic, in Zulip's format.
func topicSetting(channel int64, topic string, policy, at int64, emptyTopic bool) map[string]any {
	if topic == "" && !emptyTopic {
		topic = EmptyTopic
	}
	return map[string]any{"stream_id": channel, "topic_name": topic, "last_updated": at, "visibility_policy": policy}
}

func (s *Service) liveTopics(live *events.Service) {
	live.State("muted_topics", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) (err error) {
		state["muted_topics"], err = mutedTopics(ctx, tx, c.User.ID)
		return err
	})
	// Also topics of archived channels: a program that begins now would miss them when the
	// channel comes back.
	live.State("user_topic", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w events.Wishes, state map[string]any) error {
		rows, err := tx.Query(ctx, `SELECT t.channel_id, t.topic, t.policy, extract(epoch FROM t.updated_at)::bigint FROM user_topics t
			WHERE t.user_id = $1 ORDER BY t.updated_at, t.channel_id, t.topic`, c.User.ID)
		if err != nil {
			return err
		}
		state["user_topics"], err = pgx.AppendRows([]map[string]any{}, rows, func(row pgx.CollectableRow) (map[string]any, error) {
			var channel, policy, at int64
			var topic string
			err := row.Scan(&channel, &topic, &policy, &at)
			return topicSetting(channel, topic, policy, at, w.EmptyTopic), err
		})
		return err
	})
	live.State("recent_private_conversations", func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		rows, err := tx.Query(ctx, `SELECT v.people, m.message_id FROM conversation_people p JOIN conversations v USING (conversation_id) CROSS JOIN LATERAL (
				SELECT m.message_id FROM messages m WHERE m.conversation_id = p.conversation_id ORDER BY m.message_id DESC LIMIT 1) m
			WHERE p.user_id = $1 ORDER BY m.message_id DESC LIMIT 1000`, c.User.ID)
		if err != nil {
			return err
		}
		state["recent_private_conversations"], err = pgx.AppendRows([]map[string]any{}, rows, func(row pgx.CollectableRow) (map[string]any, error) {
			var u unread
			err := row.Scan(&u.people, &u.id)
			return map[string]any{"user_ids": u.others(c.User.ID), "max_message_id": u.id}, err
		})
		return err
	})
	live.Kind("muted_topics", func(ctx context.Context, tx pgx.Tx, to *events.Reader, _ events.Change) ([]map[string]any, error) {
		all, err := mutedTopics(ctx, tx, to.ID)
		return []map[string]any{{"muted_topics": all}}, err
	})
	live.Kind("user_topic", func(_ context.Context, _ pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		return []map[string]any{topicSetting(c.Object, c.Property, c.About[0], c.About[1], to.EmptyTopic)}, nil
	})
}
