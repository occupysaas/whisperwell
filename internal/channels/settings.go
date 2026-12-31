// Adapted from Zulip: zerver/views/streams.py, zerver/lib/streams.py,
// zerver/actions/streams.py and zerver/actions/default_streams.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A change is checked as a whole and
// saved completely or not at all.

package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

var (
	errNotAdministered = zulipapi.Fail("You do not have permission to administer this channel.")
	errNoContent       = zulipapi.Fail("Channel content access is required.")
	errParameters      = zulipapi.Fail("Invalid parameters")
	errDefaultPrivate  = zulipapi.Fail("A default channel cannot be private.")
)

// folderChange tells "no folder" (null) from "not sent".
type folderChange struct {
	sent bool
	id   *int64
}

func (f *folderChange) UnmarshalJSON(data []byte) error {
	f.sent = true
	return json.Unmarshal(data, &f.id)
}

// state is what a change of a channel starts from.
type state struct {
	id                                        int64
	name                                      string
	archived, private, sharedHistory, isUsual bool
	canOpen                                   bool
}

// administered finds a channel that u may change, archived ones too. Someone who
// doesn't know of it doesn't learn that it exists.
func administered(ctx context.Context, tx pgx.Tx, u auth.User, id int64) (s state, err error) {
	var may bool
	err = tx.QueryRow(ctx, `SELECT c.channel_id, c.name, c.archived, c.private, c.shared_history, c.is_default, f.can_open, f.administers
		FROM channels c JOIN channels_for($1) f USING (channel_id) WHERE c.channel_id = $2`, u.ID, id).
		Scan(&s.id, &s.name, &s.archived, &s.private, &s.sharedHistory, &s.isUsual, &s.canOpen, &may)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return s, errNoChannel
	case err == nil && !may:
		return s, errNotAdministered
	}
	return s, err
}

func (s *Service) update(c *zulipapi.Call) (any, error) {
	var in struct {
		Name          *string        `json:"new_name"`
		Description   *string        `json:"description"`
		Private       *bool          `json:"is_private"`
		WebPublic     bool           `json:"is_web_public"`
		SharedHistory *bool          `json:"history_public_to_subscribers"`
		Default       *bool          `json:"is_default_stream"`
		Retention     *Retention     `json:"message_retention_days"`
		DefaultPush   *bool          `json:"default_push_notifications"`
		Archived      *bool          `json:"is_archived"`
		Folder        folderChange   `json:"folder_id"`
		TopicsPolicy  *string        `json:"topics_policy"`
		Add           *people.Change `json:"can_add_subscribers_group"`
		Administer    *people.Change `json:"can_administer_channel_group"`
		CreateTopic   *people.Change `json:"can_create_topic_group"`
		DeleteAny     *people.Change `json:"can_delete_any_message_group"`
		DeleteOwn     *people.Change `json:"can_delete_own_message_group"`
		MoveOut       *people.Change `json:"can_move_messages_out_of_channel_group"`
		MoveWithin    *people.Change `json:"can_move_messages_within_channel_group"`
		Remove        *people.Change `json:"can_remove_subscribers_group"`
		Resolve       *people.Change `json:"can_resolve_topics_group"`
		Send          *people.Change `json:"can_send_message_group"`
		Subscribe     *people.Change `json:"can_subscribe_group"`
	}
	if err := people.Read(c, &in); err != nil {
		return nil, err
	}
	// In the order of people.ChannelSettings.
	changes := []*people.Change{in.Add, in.Administer, in.CreateTopic, in.DeleteAny, in.DeleteOwn, in.MoveOut, in.MoveWithin, in.Remove, in.Resolve, in.Send, in.Subscribe}
	for i, change := range changes {
		if err := change.Check(people.ChannelSettings[i]); err != nil {
			return nil, err
		}
	}
	if in.Description != nil {
		text, err := cleanDescription("description", *in.Description)
		if err != nil {
			return nil, err
		}
		in.Description = &text
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		in.Name = &name
	}
	ctx := c.Request.Context()
	return nil, s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		was, err := administered(ctx, tx, u, c.ID("stream_id"))
		if err != nil {
			return err
		}
		is := was
		if in.Private != nil {
			is.private = *in.Private
			is.sharedHistory = !is.private // the usual history of each kind
		}
		if in.SharedHistory != nil {
			is.sharedHistory = *in.SharedHistory
		}
		if in.Default != nil {
			is.isUsual = *in.Default
		}
		// Archiving is an operation of its own, and Zulip ignores "true" here.
		if in.Archived != nil && !*in.Archived {
			is.archived = false
		}
		switch {
		case in.WebPublic && (is.private || !is.sharedHistory), !is.private && !is.sharedHistory:
			return errParameters
		case is.private && is.isUsual:
			return errDefaultPrivate
		case in.Private != nil && !was.canOpen:
			return errNoContent
		}
		if in.Private != nil {
			kind := access.CreatePublicChannel
			if is.private {
				kind = access.CreatePrivateChannel
			}
			if err := need(ctx, tx, u, kind); err != nil {
				return err
			}
		}
		if in.WebPublic {
			return errWebPublic
		}
		if in.TopicsPolicy != nil && *in.TopicsPolicy != "inherit" {
			if err := need(ctx, tx, u, access.SetTopicsPolicy); err != nil {
				return err
			}
		}
		switch {
		case in.Default != nil && !u.Administrator():
			return zulipapi.Fail("You do not have permission to change default channels.")
		case is.isUsual && is.archived:
			return zulipapi.Fail("An archived channel can't be a default channel.")
		case in.Retention != nil && u.Role != auth.Owner:
			return people.ErrOwnerOnly
		case in.Retention != nil && in.Retention.Wrong != nil:
			return in.Retention.Wrong
		case in.DefaultPush != nil && !u.Administrator():
			return people.ErrNotAllowed
		}
		if in.Archived != nil && !*in.Archived {
			if !was.archived {
				return zulipapi.Fail("Channel is not currently deactivated")
			}
			var anybody bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM subscriptions WHERE channel_id = $1 AND active)", was.id).Scan(&anybody); err != nil {
				return err
			}
			if is.private && !anybody {
				return zulipapi.Fail("Channel is private and have no subscribers")
			}
		}
		if in.DeleteAny != nil || in.DeleteOwn != nil {
			if err := need(ctx, tx, u, access.SetDeletePolicy); err != nil {
				return err
			}
		}
		if in.Name != nil {
			if err := freeName(ctx, tx, was, *in.Name); err != nil {
				return err
			}
		}
		if in.Folder.id != nil {
			if err := checkFolder(ctx, tx, *in.Folder.id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE channels SET name = coalesce($2, name), description = coalesce($3, description), private = $4, shared_history = $5,
				is_default = $6, default_push = coalesce($7, default_push), archived = $8, topics_policy = coalesce($9, topics_policy),
				folder_id = CASE WHEN $10 THEN $11 ELSE folder_id END
			WHERE channel_id = $1`, was.id, in.Name, in.Description, is.private, is.sharedHistory, is.isUsual, in.DefaultPush, is.archived, in.TopicsPolicy,
			in.Folder.sent, in.Folder.id); err != nil {
			return err
		}
		if in.Retention != nil {
			if _, err := tx.Exec(ctx, "UPDATE channels SET message_retention_days = $2 WHERE channel_id = $1", was.id, in.Retention.Days); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SELECT settle_retention()"); err != nil {
				return err
			}
		}
		for i, change := range changes {
			setting := people.ChannelSettings[i]
			changed, err := people.ChangeSetting(ctx, tx, "channels", "channel_id", was.id, setting, change)
			if err != nil {
				return err
			}
			// These two let people read it, so whoever can't read it can't choose them.
			if changed && !was.canOpen && (change == in.Add || change == in.Subscribe) {
				return errNoContent
			}
		}
		// The state after all changes counts.
		if is.sharedHistory {
			return nil
		}
		var fits bool
		if err := tx.QueryRow(ctx, "SELECT can_create_topic_group = system_group($2) FROM channels WHERE channel_id = $1", was.id, everyone).Scan(&fits); err != nil {
			return err
		}
		if !fits {
			return errProtected
		}
		return nil
	})
}

// freeName checks a new name for a channel. Other capitals are fine.
func freeName(ctx context.Context, tx pgx.Tx, was state, name string) error {
	if name == was.name {
		return zulipapi.Fail("Channel already has that name.")
	}
	if err := checkName(name); err != nil {
		return err
	}
	var taken bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channels WHERE lower(name) = lower($2) AND channel_id <> $1)", was.id, name).Scan(&taken)
	if err == nil && taken {
		err = nameTaken(name)
	}
	return err
}

func (s *Service) archive(c *zulipapi.Call) (any, error) {
	if err := c.Read(&struct{}{}); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	return nil, s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		was, err := administered(ctx, tx, u, c.ID("stream_id"))
		if err != nil {
			return err
		}
		if was.archived {
			return zulipapi.Fail("Channel is already deactivated")
		}
		_, err = tx.Exec(ctx, "UPDATE channels SET archived = true, is_default = false WHERE channel_id = $1", was.id)
		return err
	})
}

// setDefault adds a channel to the default ones, or takes it out.
func (s *Service) setDefault(wanted bool) zulipapi.Handler {
	return func(c *zulipapi.Call) (any, error) {
		if !c.User.Administrator() {
			return nil, people.ErrAdminOnly
		}
		var in struct {
			ID int64 `json:"stream_id"`
		}
		if err := c.Read(&in); err != nil {
			return nil, err
		}
		ctx := c.Request.Context()
		return nil, s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
			if !u.Administrator() {
				return people.ErrAdminOnly
			}
			var private, open bool
			err := tx.QueryRow(ctx, `SELECT c.private, f.can_open FROM channels c JOIN channels_for($1) f USING (channel_id)
				WHERE c.channel_id = $2 AND NOT c.archived`, u.ID, in.ID).Scan(&private, &open)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && wanted && !open {
				return errNoChannel
			}
			if err != nil {
				return err
			}
			if wanted && private {
				return zulipapi.Fail("Private channels cannot be made default.")
			}
			_, err = tx.Exec(ctx, "UPDATE channels SET is_default = $2 WHERE channel_id = $1 AND is_default <> $2", in.ID, wanted)
			return err
		})
	}
}

// ownSettings are the columns of what someone sets for a channel that they are in.
var ownSettings = map[string]string{
	"is_muted":                 "muted",
	"pin_to_top":               "pinned",
	"desktop_notifications":    "desktop_notifications",
	"audible_notifications":    "audible_notifications",
	"push_notifications":       "push_notifications",
	"email_notifications":      "email_notifications",
	"wildcard_mentions_notify": "wildcard_mentions_notify",
}

// ownChange is a change of one of them.
type ownChange struct {
	Channel  *int64          `json:"stream_id"`
	Property *string         `json:"property"`
	Value    json.RawMessage `json:"value"`
}

// read returns the column and what it gets.
func (o ownChange) read() (column string, value any, err error) {
	var text string
	var on bool
	property := *o.Property
	isText := json.Unmarshal(o.Value, &text) == nil
	if property == "color" {
		if !isText || !colorForm.MatchString(text) {
			return "", nil, zulipapi.Fail("color is not a valid hex color code")
		}
		return "color", text, nil
	}
	column, known := ownSettings[property]
	home := property == "in_home_view" // the opposite of is_muted, for old programs
	if !known && !home {
		return "", nil, zulipapi.Fail("Unknown subscription property: " + property)
	}
	if string(o.Value) == "null" || json.Unmarshal(o.Value, &on) != nil {
		return "", nil, zulipapi.Fail(property + " is not a boolean")
	}
	if home {
		return "muted", !on, nil
	}
	return column, on, nil
}

// changeOwn saves someone's own settings. Nobody else's rights depend on them, so
// this doesn't wait for other changes, only for those to the same rows.
func (s *Service) changeOwn(ctx context.Context, u auth.User, changes []ownChange) error {
	columns, values := make([]string, len(changes)), make([]any, len(changes))
	for i, change := range changes {
		var err error
		if columns[i], values[i], err = change.read(); err != nil {
			return err
		}
	}
	ids := make([]int64, len(changes))
	for i, change := range changes {
		ids[i] = *change.Channel
	}
	return s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		// Always in the same order, so that two requests can't block each other.
		if _, err := tx.Exec(ctx, "SELECT FROM subscriptions WHERE user_id = $1 AND channel_id = ANY($2) ORDER BY channel_id FOR NO KEY UPDATE", u.ID, ids); err != nil {
			return err
		}
		for i, change := range changes {
			tag, err := tx.Exec(ctx, "UPDATE subscriptions s SET "+columns[i]+` = $3 FROM channels c
				WHERE s.user_id = $1 AND s.channel_id = $2 AND s.active AND c.channel_id = s.channel_id AND NOT c.archived`, u.ID, *change.Channel, values[i])
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				continue
			}
			var open bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM channels_for($1) f JOIN channels c USING (channel_id)
				WHERE f.channel_id = $2 AND f.can_open AND NOT c.archived)`, u.ID, *change.Channel).Scan(&open); err != nil {
				return err
			}
			if !open {
				return errNoChannel
			}
			return zulipapi.Fail(fmt.Sprintf("Not subscribed to channel ID %d", *change.Channel))
		}
		return nil
	})
}

func (s *Service) changeSubscriptions(c *zulipapi.Call) (any, error) {
	var in struct {
		Changes []ownChange `json:"subscription_data"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	for i, one := range in.Changes {
		for _, field := range []struct {
			name    string
			missing bool
		}{{"stream_id", one.Channel == nil}, {"property", one.Property == nil}, {"value", one.Value == nil}} {
			if field.missing {
				return nil, zulipapi.Fail(fmt.Sprintf(`subscription_data[%d]["%s"] field is missing: Field required`, i, field.name))
			}
		}
	}
	return nil, s.changeOwn(c.Request.Context(), c.User, in.Changes)
}

func (s *Service) changeSubscription(c *zulipapi.Call) (any, error) {
	id := c.ID("stream_id")
	change := ownChange{Channel: &id}
	if err := c.Read(&change); err != nil {
		return nil, err
	}
	change.Channel = &id
	return nil, s.changeOwn(c.Request.Context(), c.User, []ownChange{change})
}
