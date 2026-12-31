// Adapted from Zulip: zerver/models/realms.py and zerver/models/users.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with the permissions that this server
// asks for. The answers come from functions in the database, which queries use too.

// Package access says who may do what. Everything that has to know asks here or
// the same functions in the database.
package access

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Permission is something that people may do in the whole organization.
type Permission string

const (
	AddToChannels        Permission = "can_add_subscribers_group"
	CreateGroups         Permission = "can_create_groups"
	CreatePrivateChannel Permission = "can_create_private_channel_group"
	CreateBots           Permission = "can_create_bots_group"
	CreateWebhooks       Permission = "can_create_write_only_bots_group"
	AddCustomEmoji       Permission = "can_add_custom_emoji_group"
	CreatePublicChannel  Permission = "can_create_public_channel_group"
	DirectMessages       Permission = "direct_message_permission_group"
	Invite               Permission = "can_invite_users_group"
	ManageAllGroups      Permission = "can_manage_all_groups"
	MentionMany          Permission = "can_mention_many_users_group"
	SetDeletePolicy      Permission = "can_set_delete_message_policy_group"
	SetTopicsPolicy      Permission = "can_set_topics_policy_group"
	StartConversations   Permission = "direct_message_initiator_group"
	InviteSeveral        Permission = "create_multiuse_invite_group"
)

// Rule says who can get a permission, and who gives it.
type Rule struct {
	Permission
	Owners   bool // only owners change it
	Everyone bool // guests can have it
	Somebody bool // it can't be nobody
}

// Rules are all permissions, in the order in which people see them.
var Rules = []Rule{
	{Permission: CreatePublicChannel},
	{Permission: CreatePrivateChannel},
	{Permission: AddToChannels},
	{Permission: AddCustomEmoji},
	{Permission: CreateBots},
	{Permission: CreateWebhooks},
	{Permission: MentionMany, Everyone: true},
	{Permission: "can_move_messages_between_topics_group", Everyone: true},
	{Permission: "can_move_messages_between_channels_group", Everyone: true},
	{Permission: "can_resolve_topics_group", Everyone: true},
	{Permission: "can_delete_any_message_group", Everyone: true},
	{Permission: "can_delete_own_message_group", Everyone: true},
	{Permission: SetTopicsPolicy, Everyone: true},
	{Permission: SetDeletePolicy},
	{Permission: StartConversations, Everyone: true},
	{Permission: DirectMessages, Everyone: true},
	{Permission: Invite, Owners: true},
	{Permission: InviteSeveral, Owners: true},
	{Permission: CreateGroups, Owners: true},
	{Permission: ManageAllGroups, Owners: true, Somebody: true},
}

// Querier is a connection, a pool or a transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// May says whether someone has a permission.
func May(ctx context.Context, db Querier, person int64, p Permission) (ok bool, err error) {
	err = db.QueryRow(ctx, "SELECT has_permission($1, $2)", person, string(p)).Scan(&ok)
	return ok, err
}

// InGroup says whether someone is in a group, directly or through another.
func InGroup(ctx context.Context, db Querier, person, group int64) (ok bool, err error) {
	err = db.QueryRow(ctx, "SELECT is_in_group($1, $2)", person, group).Scan(&ok)
	return ok, err
}

// Readable returns those of the messages that someone may read. One that is missing
// may not be there or may not be theirs to read, and nobody should be told which.
// Whoever wants to do something with a message asks this first, and then for the
// permission.
func Readable(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, person int64, messages []int64) ([]int64, error) {
	rows, err := db.Query(ctx, "SELECT may_read($1, $2)", person, messages)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
