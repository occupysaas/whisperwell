// Adapted from Zulip: zerver/lib/events.py, zerver/lib/event_types.py,
// zerver/actions/users.py, zerver/actions/user_settings.py,
// zerver/actions/user_groups.py and zerver/actions/realm_settings.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An event is read when it's sent.

package people

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Live adds the events and the state about people and groups, and the events about
// invitations.
func (s *Service) Live(live *events.Service) {
	settingsLive(live)
	s.presenceLive(live)
	mutesLive(live)
	alertsLive(live)
	statusesLive(live)
	fieldsLive(live)
	live.Kind("realm_user", readPerson)
	live.Kind("user_group", readGroup)
	live.Kind("invites_changed", func(context.Context, pgx.Tx, *events.Reader, events.Change) ([]map[string]any, error) {
		return []map[string]any{{}}, nil // whoever wants to know more asks
	})
	live.State("realm_user", s.peopleState)
	live.State("realm_user_groups", func(ctx context.Context, tx pgx.Tx, _ *zulipapi.Call, w events.Wishes, state map[string]any) (err error) {
		state["realm_user_groups"], err = groupsIn(ctx, tx, w.Deactivated, nil)
		return err
	})
}

// Permissions are the values of all permissions, in Zulip's format.
func Permissions(ctx context.Context, tx pgx.Tx) (map[access.Permission]json.RawMessage, error) {
	all := map[access.Permission]json.RawMessage{}
	batch := &pgx.Batch{}
	for _, rule := range access.Rules {
		batch.Queue("SELECT " + valueSQL("p."+string(rule.Permission)) + " FROM permissions p").QueryRow(func(row pgx.Row) error {
			var value json.RawMessage
			err := row.Scan(&value)
			all[rule.Permission] = value
			return err
		})
	}
	return all, tx.SendBatch(ctx, batch).Close()
}

func (s *Service) peopleState(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
	everyone, err := profiles(ctx, tx, c.User.ID, s.domain(c), condition{sql: "true"}, true)
	if err != nil {
		return err
	}
	lists := map[string][]profile{"realm_users": {}, "realm_non_active_users": {}, "cross_realm_bots": {}}
	for _, p := range everyone {
		list := "realm_users"
		if p.SystemBot {
			list = "cross_realm_bots"
		} else {
			if !*p.IsActive {
				list = "realm_non_active_users"
			}
			p.IsActive = nil // the list says it
		}
		lists[list] = append(lists[list], p)
		if p.UserID != c.User.ID {
			continue
		}
		state["user_id"], state["full_name"], state["email"], state["delivery_email"] = p.UserID, p.FullName, p.Email, p.DeliveryEmail
		state["is_owner"], state["is_admin"], state["is_moderator"], state["is_guest"] = p.IsOwner, p.IsAdmin, p.Role <= auth.Moderator, p.IsGuest
		state["avatar_url"], state["avatar_url_medium"], state["avatar_source"] = p.AvatarURL, p.avatarMedium, p.avatarSource
	}
	for name, list := range lists {
		state[name] = list
	}
	var public, private, invite bool
	err = tx.QueryRow(ctx, "SELECT has_permission($1, $2), has_permission($1, $3), has_permission($1, $4)", c.User.ID,
		access.CreatePublicChannel, access.CreatePrivateChannel, access.Invite).Scan(&public, &private, &invite)
	state["can_create_public_streams"], state["can_create_private_streams"], state["can_create_web_public_streams"] = public, private, false
	state["can_create_streams"], state["can_invite_others_to_realm"] = public || private, invite
	return err
}

func readPerson(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	var reader int64
	var domain string
	if to != nil {
		reader, domain = to.ID, to.Domain
	}
	if c.Property == "custom_profile_field" {
		var visible bool
		if to != nil {
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users u WHERE u.user_id = $2 AND "+knownTo+")", reader, c.Object).Scan(&visible)
			if err != nil || !visible {
				return nil, err
			}
		}
		return []map[string]any{{"op": "update", "person": map[string]any{"user_id": c.Object, c.Property: json.RawMessage(c.Note)}}}, nil
	}
	ids := c.About // one event can be about the addresses of many
	if ids == nil {
		ids = []int64{c.Object}
	}
	found, err := profiles(ctx, tx, reader, domain, condition{"u.user_id = ANY($1)", []any{ids}}, false)
	if err != nil {
		return nil, err
	}
	all := []map[string]any{}
	for _, now := range found {
		person := map[string]any{"user_id": now.UserID}
		switch c.Property {
		case "":
			all = append(all, map[string]any{"op": "add", "person": now})
			continue
		case "full_name":
			person["full_name"] = now.FullName
		case "delivery_email":
			person["delivery_email"] = now.DeliveryEmail // or null, if they may not see it
		case "new_email":
			person["new_email"] = now.Email
		case "timezone":
			person["email"], person["timezone"] = now.Email, now.Timezone
		case "bot_owner_id":
			person["bot_owner_id"] = now.BotOwnerID
		case "avatar":
			person["avatar_url"], person["avatar_url_medium"], person["avatar_source"], person["avatar_version"] = now.AvatarURL, now.avatarMedium, now.avatarSource, now.AvatarVersion
		case "role":
			person["role"] = now.Role
		case "is_active":
			person["is_active"] = c.Note == "true"
		default:
			continue // a newer server saved it
		}
		all = append(all, map[string]any{"op": "update", "person": person})
	}
	return all, nil
}

func readGroup(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	list := map[string]string{"add_members": "user_ids", "remove_members": "user_ids", "add_subgroups": "direct_subgroup_ids", "remove_subgroups": "direct_subgroup_ids"}[c.Op]
	if list != "" {
		return []map[string]any{{"op": c.Op, "group_id": c.Object, list: c.About}}, nil
	}
	knows := to == nil || to.Deactivated
	off := c.Property == "deactivated" && c.Note == "deactivated"
	if off && !knows {
		return []map[string]any{{"op": "remove", "group_id": c.Object}}, nil
	}
	all, err := groupsIn(ctx, tx, knows, &c.Object) // none if it's turned off and they don't know it
	if err != nil || len(all) == 0 {
		return nil, err
	}
	if c.Op == "add" || c.Property == "deactivated" && !knows {
		// Who was in it then. What changed since comes later.
		if err := json.Unmarshal([]byte(c.Note), &all[0]); err != nil {
			return nil, err
		}
		return []map[string]any{{"op": "add", "group": all[0]}}, nil
	}
	data, err := json.Marshal(all[0])
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	value := fields[c.Property]
	if c.Property == "deactivated" {
		return []map[string]any{{"op": "update", "group_id": c.Object, "data": map[string]any{c.Property: off}}}, nil
	}
	return []map[string]any{{"op": "update", "group_id": c.Object, "data": map[string]any{c.Property: value}}}, nil
}

func settingsLive(live *events.Service) {
	for _, kind := range []string{"user_settings", "realm_user_settings_defaults"} {
		live.Kind(kind, func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
			value := json.RawMessage(c.Note)
			body := map[string]any{"op": "update", "property": c.Property, "value": value}
			if c.Property == "default_language" {
				var code string
				if err := json.Unmarshal(value, &code); err != nil {
					return nil, err
				}
				body["language_name"] = display.English.Languages().Name(language.Make(code))
			}
			return []map[string]any{body}, nil
		})
		live.State(kind, func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
			ids := []int64{c.User.ID}
			if kind == "realm_user_settings_defaults" {
				ids = nil
			}
			all, err := storedSettings(ctx, tx, ids, false)
			if err != nil {
				return err
			}
			values := all[0].values
			for k, d := range settings {
				if ids == nil && k == "timezone" {
					continue
				}
				if _, ok := values[k]; !ok {
					values[k] = d.initial
				}
			}
			values["available_notification_sounds"] = sounds
			values["emojiset_choices"] = []map[string]string{{"key": "google", "text": "Google"}, {"key": "twitter", "text": "Twitter"}, {"key": "text", "text": "Plain text"}}
			state[kind] = values
			return nil
		})
	}
}
