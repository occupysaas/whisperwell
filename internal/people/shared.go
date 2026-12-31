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
	"fmt"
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

// The settings of a channel that Go looks at. The database looks at the others.
var (
	CanCreateTopic      = setting{name: "can_create_topic_group", everyone: true, usual: everyoneGroup}
	MoveTopics          = setting{name: "can_move_messages_between_topics_group", everyone: true, usual: nobodyGroup}
	MoveChannels        = setting{name: "can_move_messages_between_channels_group", everyone: true, usual: nobodyGroup}
	Resolve             = setting{name: "can_resolve_topics_group", everyone: true, usual: nobodyGroup}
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

// Active returns the active person or bot with this number.
func Active(ctx context.Context, tx pgx.Tx, id int64) error {
	var active bool
	err := tx.QueryRow(ctx, "SELECT active FROM users WHERE user_id = $1 AND server_bot IS NULL", id).Scan(&active)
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

// ByAddress returns the number of the person or bot with an address that the caller
// sees, or 0. It doesn't tell an address that they don't see from one that nobody has.
func (s *Service) ByAddress(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, address string) (id int64, err error) {
	who := s.withEmail(c, strings.TrimSpace(savable(address)))
	err = tx.QueryRow(ctx, "SELECT u.user_id FROM users u WHERE "+who.sql, who.args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// savable is text that PostgreSQL can compare. No address has what is left out.
func savable(text string) string { return strings.ReplaceAll(text, "\x00", "\uFFFF") }

// PublicEmail returns what everyone sees as someone's address: their own if it's for
// everyone, and else the one that stands in for it.
func (s *Service) PublicEmail(c *zulipapi.Call, id int64, email string, everyone bool) string {
	return Address(s.domain(c), id, email, everyone)
}

// Address is PublicEmail for a site with this domain.
func Address(domain string, id int64, email string, everyone bool) string {
	if everyone {
		return email
	}
	return fmt.Sprintf("user%d@%s", id, domain)
}

// Domain is the domain in the addresses that stand in for others.
func (s *Service) Domain(c *zulipapi.Call) string { return s.domain(c) }

// Picture is the picture of everyone, until U3 brings real ones. The address is ours,
// so nobody else learns who uses the server.
const Picture = "/avatar.png"

// InvalidCharacter finds the first character that Zulip doesn't take in the name of a
// channel or topic, counted from 1.
func InvalidCharacter(text string) int {
	position := 0
	for _, r := range text {
		position++
		if r < 0x20 || r >= 0x7f && r < 0xa0 || r >= 0xfdd0 && r < 0xfdf0 || r&0xfffe == 0xfffe {
			return position
		}
	}
	return 0
}

// Find returns the numbers of active people and bots, each once.
func (s *Service) Find(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, p Principals) ([]int64, error) {
	ids := slices.Clone(p.IDs)
	for _, address := range p.Addresses {
		id, err := s.ByAddress(ctx, tx, c, address)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, errNobody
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
