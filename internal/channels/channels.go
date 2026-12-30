// Adapted from Zulip: zerver/views/streams.py, zerver/lib/streams.py,
// zerver/lib/subscription_info.py and zerver/lib/string_validation.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. One query decides who sees a channel,
// and each request is done completely or not at all.

// Package channels answers the operations for channels and who is in them.
package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service answers the operations for channels.
type Service struct {
	DB     *pgxpool.Pool
	People *people.Service
}

// Channels adds Zulip's operations for channels.
func (s *Service) Channels(a *zulipapi.API) {
	a.Handle("get-streams", s.list)
	a.Handle("get-stream-by-id", s.get)
	a.Handle("get-stream-id", s.getID)
	a.Handle("get-subscribers", s.subscribers)
	a.Handle("create-channel", s.create)
	a.Handle("get-subscriptions", s.subscriptions)
	a.Handle("subscribe", s.subscribe)
	a.Handle("unsubscribe", s.unsubscribe)
	a.Handle("get-subscription-status", s.isSubscribed)
	a.Handle("get-user-channels", s.channelsOf)
	a.Handle("update-stream", s.update)
	a.Handle("archive-stream", s.archive)
	a.Handle("add-default-stream", s.setDefault(true))
	a.Handle("remove-default-stream", s.setDefault(false))
	a.Handle("update-subscription-settings", s.changeSubscriptions)
	a.Handle("update-subscription-property", s.changeSubscription)
	a.Handle("get-channel-folders", s.folders)
	a.Handle("create-channel-folder", s.createFolder)
	a.Handle("update-channel-folder", s.updateFolder)
	a.Handle("patch-channel-folders", s.sortFolders)
}

const (
	maxName        = 60
	maxDescription = 1024
)

var errNoChannel = zulipapi.Fail("Invalid channel ID")

func nameTaken(name string) error {
	return &zulipapi.Error{Status: http.StatusConflict, Code: "CHANNEL_ALREADY_EXISTS", Message: "Channel '" + name + "' already exists", Data: map[string]any{"channel_name": name}}
}

// channel is a channel in Zulip's format.
type channel struct {
	ID                  int64           `json:"stream_id"`
	Name                string          `json:"name"`
	Description         string          `json:"description"`
	RenderedDescription string          `json:"rendered_description"`
	DateCreated         int64           `json:"date_created"`
	CreatorID           *int64          `json:"creator_id"`
	Archived            bool            `json:"is_archived"`
	Private             bool            `json:"invite_only"`
	WebPublic           bool            `json:"is_web_public"`
	SharedHistory       bool            `json:"history_public_to_subscribers"`
	DefaultPush         bool            `json:"default_push_notifications"`
	TopicsPolicy        string          `json:"topics_policy"`
	FolderID            *int64          `json:"folder_id"`
	PostPolicy          int             `json:"stream_post_policy"`
	AnnouncementOnly    bool            `json:"is_announcement_only"`
	Subscribers         int             `json:"subscriber_count"`
	RetentionDays       *int            `json:"message_retention_days"`
	FirstMessageID      *int64          `json:"first_message_id"`
	RecentlyActive      bool            `json:"is_recently_active"`
	WeeklyTraffic       *int            `json:"stream_weekly_traffic"`
	Add                 json.RawMessage `json:"can_add_subscribers_group"`
	Administer          json.RawMessage `json:"can_administer_channel_group"`
	CreateTopic         json.RawMessage `json:"can_create_topic_group"`
	DeleteAny           json.RawMessage `json:"can_delete_any_message_group"`
	DeleteOwn           json.RawMessage `json:"can_delete_own_message_group"`
	MoveOut             json.RawMessage `json:"can_move_messages_out_of_channel_group"`
	MoveWithin          json.RawMessage `json:"can_move_messages_within_channel_group"`
	Remove              json.RawMessage `json:"can_remove_subscribers_group"`
	Resolve             json.RawMessage `json:"can_resolve_topics_group"`
	Send                json.RawMessage `json:"can_send_message_group"`
	Subscribe           json.RawMessage `json:"can_subscribe_group"`

	// Default is only there if the program asked for it.
	Default *bool `json:"is_default,omitempty"`
	*subscription

	age    int   // in days
	recent int64 // messages in the last 28 days
}

// subscription is what someone set for a channel that they are in.
type subscription struct {
	Color     string  `json:"color"`
	Muted     bool    `json:"is_muted"`
	InHome    bool    `json:"in_home_view"`
	Pinned    bool    `json:"pin_to_top"`
	Desktop   *bool   `json:"desktop_notifications"`
	Audible   *bool   `json:"audible_notifications"`
	Push      *bool   `json:"push_notifications"`
	Email     *bool   `json:"email_notifications"`
	Wildcards *bool   `json:"wildcard_mentions_notify"`
	People    []int64 `json:"subscribers,omitempty"`
}

// peopleIn are the active people in the channel c.
const peopleIn = "FROM subscriptions p JOIN users pu USING (user_id) WHERE p.channel_id = c.channel_id AND p.active AND pu.active"

// oldest joins the first message that the caller, $1, may read in each channel.
const oldest = "LEFT JOIN first_messages($1) o ON o.channel_id = c.channel_id"

// columns are what channel.fields takes, with oldest.
var columns = func() string {
	sql := `c.channel_id, c.name, c.description, extract(epoch FROM c.created_at)::bigint, c.creator_id, c.archived, c.private,
		c.shared_history, c.default_push, c.topics_policy, c.folder_id,
		coalesce((SELECT CASE name WHEN 'role:administrators' THEN 2 WHEN 'role:fullmembers' THEN 3 WHEN 'role:moderators' THEN 4 END
			FROM groups WHERE group_id = c.can_send_message_group AND system), 1),
		(SELECT count(*) ` + peopleIn + `), o.message_id,
		c.created_at > now() - interval '180 days' OR EXISTS (SELECT FROM channel_days d WHERE d.channel_id = c.channel_id AND d.day > now() - interval '180 days'),
		extract(day FROM now() - c.created_at)::int,
		(SELECT coalesce(sum(d.messages), 0) FROM channel_days d WHERE d.channel_id = c.channel_id AND d.day > (now() AT TIME ZONE 'UTC')::date - 28)::bigint`
	for _, s := range people.ChannelSettings {
		sql += ", " + people.ValueSQL("c."+s.Name())
	}
	return sql
}()

// fields are in the order of columns, and the settings in that of people.ChannelSettings.
func (c *channel) fields() []any {
	return []any{&c.ID, &c.Name, &c.Description, &c.DateCreated, &c.CreatorID, &c.Archived, &c.Private,
		&c.SharedHistory, &c.DefaultPush, &c.TopicsPolicy, &c.FolderID, &c.PostPolicy, &c.Subscribers,
		&c.FirstMessageID, &c.RecentlyActive, &c.age, &c.recent,
		&c.Add, &c.Administer, &c.CreateTopic, &c.DeleteAny, &c.DeleteOwn, &c.MoveOut, &c.MoveWithin, &c.Remove, &c.Resolve, &c.Send, &c.Subscribe}
}

// complete adds what follows from the rest.
func (c *channel) complete() {
	c.AnnouncementOnly = c.PostPolicy == 2
	c.WeeklyTraffic = weeklyTraffic(c.age, c.recent)
	c.RenderedDescription = rendered(c.Description)
}

// weeklyTraffic is about how many messages come in a week, with two digits that count.
// A channel of less than a week has no number yet.
func weeklyTraffic(age int, recent int64) *int {
	if age < 7 {
		return nil
	}
	weekly := int(recent * 7 / int64(min(age, 28)))
	if weekly == 0 && recent > 0 {
		weekly = 1
	}
	unit := 1
	for weekly/unit >= 100 {
		unit *= 10
	}
	weekly = int(math.RoundToEven(float64(weekly)/float64(unit))) * unit
	return &weekly
}

// rendered is a description as HTML. M3 brings the formatting.
func rendered(text string) string {
	if text == "" {
		return ""
	}
	return "<p>" + html.EscapeString(text) + "</p>"
}

func (s *Service) list(c *zulipapi.Call) (any, error) {
	in := struct {
		Public          bool `json:"include_public"`
		WebPublic       bool `json:"include_web_public"`
		Subscribed      bool `json:"include_subscribed"`
		ExcludeArchived bool `json:"exclude_archived"`
		All             bool `json:"include_all"`
		AllActive       bool `json:"include_all_active"`
		Default         bool `json:"include_default"`
		Owner           bool `json:"include_owner_subscribed"`
		Openable        bool `json:"include_can_access_content"`
	}{Public: true, Subscribed: true, ExcludeArchived: true}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Owner && c.User.BotType != 0 {
		c.Ignore("include_owner_subscribed") // B1
	}
	rows, err := s.DB.Query(c.Request.Context(), "SELECT "+columns+`, c.is_default FROM channels c JOIN channels_for($1) f USING (channel_id) `+oldest+`
		WHERE NOT (c.archived AND $2) AND ($3 OR $4 AND f.can_open OR $5 AND f.subscribed OR $6 AND f.can_open AND NOT c.private)
		ORDER BY c.name COLLATE "C"`, c.User.ID, in.ExcludeArchived, in.All || in.AllActive, in.Openable, in.Subscribed, in.Public && c.User.Role != auth.Guest)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (one channel, err error) {
		var isDefault bool
		err = row.Scan(append(one.fields(), &isDefault)...)
		if in.Default {
			one.Default = &isDefault
		}
		one.complete()
		return one, err
	})
	return map[string]any{"streams": all}, err
}

func (s *Service) get(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	var one channel
	err := s.DB.QueryRow(c.Request.Context(), "SELECT "+columns+" FROM channels c JOIN channels_for($1) f USING (channel_id) "+oldest+" WHERE c.channel_id = $2",
		c.User.ID, c.ID("stream_id")).Scan(one.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoChannel
	}
	one.complete()
	return map[string]any{"stream": one}, err
}

func (s *Service) getID(c *zulipapi.Call) (any, error) {
	var in struct {
		Name string `json:"stream"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	var id int64
	err := s.DB.QueryRow(c.Request.Context(), `SELECT c.channel_id FROM channels c JOIN channels_for($1) f USING (channel_id)
		WHERE lower(c.name) = lower($2) AND f.can_open AND NOT c.archived`, c.User.ID, savable(strings.TrimSpace(in.Name))).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = zulipapi.Fail("Invalid channel name '" + in.Name + "'")
	}
	return map[string]any{"stream_id": id}, err
}

// savable is text that PostgreSQL can compare. No name has what is left out.
func savable(text string) string { return strings.ReplaceAll(text, "\x00", "\uFFFF") }

func (s *Service) subscribers(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	ids := []int64{}
	err := s.DB.QueryRow(c.Request.Context(), "SELECT ARRAY(SELECT user_id "+peopleIn+` ORDER BY user_id)
		FROM channels c JOIN channels_for($1) f USING (channel_id) WHERE c.channel_id = $2`, c.User.ID, c.ID("stream_id")).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoChannel
	}
	return map[string]any{"subscribers": ids}, err
}

func (s *Service) subscriptions(c *zulipapi.Call) (any, error) {
	var in struct {
		People string `json:"include_subscribers"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	// "partial" lets a server leave out people in large channels. This one doesn't.
	everybody := in.People == "true" || in.People == "partial"
	rows, err := s.DB.Query(c.Request.Context(), "SELECT "+columns+`, s.color, s.muted, s.pinned, s.desktop_notifications, s.audible_notifications,
			s.push_notifications, s.email_notifications, s.wildcard_mentions_notify,
			CASE WHEN $2 THEN ARRAY(SELECT user_id `+peopleIn+` ORDER BY user_id) END
		FROM channels c JOIN channels_for($1) f USING (channel_id) JOIN subscriptions s ON s.channel_id = c.channel_id AND s.user_id = $1 `+oldest+`
		WHERE f.subscribed AND NOT c.archived ORDER BY c.name COLLATE "C"`, c.User.ID, everybody)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (one channel, err error) {
		one.subscription = &subscription{}
		sub := one.subscription
		err = row.Scan(append(one.fields(), &sub.Color, &sub.Muted, &sub.Pinned, &sub.Desktop, &sub.Audible, &sub.Push, &sub.Email, &sub.Wildcards, &sub.People)...)
		sub.InHome = !sub.Muted
		one.complete()
		return one, err
	})
	return map[string]any{"subscriptions": all}, err
}

// ask runs a question about someone else, who has to be active.
func (s *Service) ask(c *zulipapi.Call, question func(ctx context.Context, tx pgx.Tx, person int64) error) error {
	if err := c.Read(&struct{}{}); err != nil {
		return err
	}
	ctx := c.Request.Context()
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := people.Active(ctx, tx, c.ID("user_id")); err != nil {
			return err
		}
		return question(ctx, tx, c.ID("user_id"))
	})
}

func (s *Service) isSubscribed(c *zulipapi.Call) (any, error) {
	var is bool
	err := s.ask(c, func(ctx context.Context, tx pgx.Tx, person int64) error {
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM subscriptions s WHERE s.channel_id = c.channel_id AND s.user_id = $2 AND s.active)
			FROM channels c JOIN channels_for($1) f USING (channel_id) WHERE c.channel_id = $3 AND NOT c.archived`, c.User.ID, person, c.ID("stream_id")).Scan(&is)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoChannel
		}
		return err
	})
	return map[string]any{"is_subscribed": is}, err
}

// channelsOf returns the channels of someone that the caller knows of too.
func (s *Service) channelsOf(c *zulipapi.Call) (any, error) {
	ids := []int64{}
	err := s.ask(c, func(ctx context.Context, tx pgx.Tx, person int64) error {
		return tx.QueryRow(ctx, `SELECT ARRAY(SELECT channel_id FROM subscriptions s JOIN channels_for($1) f USING (channel_id)
			WHERE s.user_id = $2 AND s.active ORDER BY channel_id)`, c.User.ID, person).Scan(&ids)
	})
	return map[string]any{"subscribed_channel_ids": ids}, err
}

func checkName(name string) error {
	if name == "" {
		return zulipapi.Fail("Channel name can't be empty.")
	}
	if len([]rune(name)) > maxName {
		return zulipapi.Fail(fmt.Sprintf("Channel name too long (limit: %d characters).", maxName))
	}
	if at := people.InvalidCharacter(name); at > 0 {
		return zulipapi.Fail(fmt.Sprintf("Invalid character in channel name, at position %d.", at))
	}
	return nil
}

// cleanDescription makes one line of a description. where names the value in an error.
func cleanDescription(where, text string) (string, error) {
	if len([]rune(text)) > maxDescription {
		return "", zulipapi.Fail(fmt.Sprintf("%s is too long (limit: %d characters)", where, maxDescription))
	}
	if strings.ContainsRune(text, 0) {
		return "", errDescription
	}
	return strings.ReplaceAll(text, "\n", " "), nil
}

var (
	errDescription = zulipapi.Fail("Invalid characters in description.")
	errWebPublic   = zulipapi.Fail("Web-public channels are not enabled.")
)

var errRetention = zulipapi.Fail("Whisperwell doesn't delete old messages yet, so message_retention_days can only be \"realm_default\".")

// retention is message_retention_days. Nothing deletes messages yet, so another
// value than the organization's is refused rather than saved.
type retention struct{ wanted bool }

func wrongDays(value any) error {
	text, ok := value.(string)
	if raw, isRaw := value.(json.RawMessage); !ok && isRaw {
		text = string(raw)
	}
	return &zulipapi.Error{Code: "REQUEST_VARIABLE_INVALID", Message: "Bad value for 'message_retention_days': " + text,
		Data: map[string]any{"var_name": "message_retention_days", "bad_value": value}}
}

func (r *retention) UnmarshalJSON(data []byte) error {
	var text string
	var days int64
	switch {
	case json.Unmarshal(data, &text) == nil:
		if text != "realm_default" && text != "unlimited" {
			return wrongDays(text)
		}
		r.wanted = text != "realm_default"
	case json.Unmarshal(data, &days) != nil || days <= 0:
		return wrongDays(json.RawMessage(data))
	default:
		r.wanted = true
	}
	return nil
}
