// Adapted from Zulip: zerver/models/streams.py and zerver/lib/user_groups.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go.

package people

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// What package channels uses of groups and people.
type (
	Setting = setting
	Value   = value
)

// The answers that more than one package gives.
var (
	ErrNotAllowed = errNotAllowed
	ErrAdminOnly  = errAdminOnly
	ErrOwnerOnly  = errOwnerOnly
	ErrGuest      = errGuest
)

// Name is the setting's name in the API and in the database.
func (s setting) Name() string { return s.name }

// The settings of a channel that this server looks at. M2 looks at the others.
var (
	CanCreateTopic      = setting{name: "can_create_topic_group", everyone: true, usual: everyoneGroup}
	CanDeleteAnyMessage = setting{name: "can_delete_any_message_group", everyone: true, usual: nobodyGroup}
	CanDeleteOwnMessage = setting{name: "can_delete_own_message_group", everyone: true, usual: nobodyGroup}
)

// ChannelSettings say who may do what in a channel. They are here because a group
// that one of them names can't be deactivated.
var ChannelSettings = []Setting{
	{name: "can_add_subscribers_group", usual: nobodyGroup},
	{name: "can_administer_channel_group"},
	CanCreateTopic,
	CanDeleteAnyMessage,
	CanDeleteOwnMessage,
	{name: "can_move_messages_out_of_channel_group", everyone: true, usual: nobodyGroup},
	{name: "can_move_messages_within_channel_group", everyone: true, usual: nobodyGroup},
	{name: "can_remove_subscribers_group", everyone: true, usual: "role:administrators"},
	{name: "can_resolve_topics_group", everyone: true, usual: nobodyGroup},
	{name: "can_send_message_group", everyone: true, usual: everyoneGroup},
	{name: "can_subscribe_group", usual: nobodyGroup},
}

// Read is Call.Read for operations with settings.
func Read(c *zulipapi.Call, into any) error { return read(c, into) }

// ValueSQL is the value of a setting's column as JSON.
func ValueSQL(column string) string { return valueSQL(column) }

// NewSetting returns the group for a setting of something that u makes: what they
// sent, or else what is usual.
func NewSetting(ctx context.Context, tx pgx.Tx, u auth.User, s Setting, sent *Value) (int64, error) {
	switch {
	case sent != nil:
		nobody, err := systemGroup(ctx, tx, nobodyGroup)
		if err != nil {
			return 0, err
		}
		return saveValue(ctx, tx, s, sent.plain(nobody))
	case s.usual != "":
		return systemGroup(ctx, tx, s.usual)
	}
	return newValue(ctx, tx, some{Members: []int64{u.ID}})
}

// IsSystemGroup says whether a group is the one with this name.
func IsSystemGroup(ctx context.Context, tx pgx.Tx, group int64, name string) (is bool, err error) {
	err = tx.QueryRow(ctx, "SELECT $1 = system_group($2)", group, name).Scan(&is)
	return is, err
}

// MayInOrganization asks for a setting of the organization that has this group.
func MayInOrganization(ctx context.Context, tx pgx.Tx, u auth.User, group string) (bool, error) {
	return mayInOrganization(ctx, tx, u, group)
}

// Active returns the active person or bot with this number.
func Active(ctx context.Context, tx pgx.Tx, id int64) error {
	var active bool
	err := tx.QueryRow(ctx, "SELECT active FROM users WHERE user_id = $1", id).Scan(&active)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNobody
	case err == nil && !active:
		return errDeactivated
	}
	return err
}

// Principals are the people that a request names: by their numbers, or by the
// addresses that whoever asks may see.
type Principals struct {
	IDs       []int64
	Addresses []string
}

func (p *Principals) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, &p.IDs) == nil {
		return nil
	}
	p.IDs = nil
	return json.Unmarshal(data, &p.Addresses)
}

// Find returns the numbers of active people and bots, each once.
func (s *Service) Find(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, p Principals) ([]int64, error) {
	ids := slices.Clone(p.IDs)
	for _, address := range p.Addresses {
		who := s.withEmail(c, strings.TrimSpace(address))
		var id int64
		err := tx.QueryRow(ctx, "SELECT u.user_id FROM users u WHERE "+who.sql, who.args...).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNobody
		}
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	ids = distinct(ids)
	for _, id := range ids {
		if err := Active(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
