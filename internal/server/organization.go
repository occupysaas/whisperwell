// Adapted from Zulip: zerver/lib/events.py and zerver/models/realms.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with what is true of this server.

package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/channels"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type object = map[string]any

// absent is what programs get for things that nobody can have here yet. The item that
// brings one of them takes it out of this list. docs/compat/register.md has all fields.
var absent = map[string]object{
	"default_stream_groups":       {"realm_default_stream_groups": []any{}},
	"device":                      {"devices": object{}},
	"drafts":                      {"drafts": []any{}},
	"giphy":                       {"giphy_api_key": ""},
	"klipy":                       {"klipy_api_key": ""},
	"navigation_views":            {"navigation_views": []any{}},
	"onboarding_steps":            {"onboarding_steps": []any{}, "navigation_tour_video_url": nil},
	"realm_domains":               {"realm_domains": []any{}},
	"realm_embedded_bots":         {"realm_embedded_bots": []any{}},
	"realm_filters":               {"realm_filters": []any{}},
	"realm_incoming_webhook_bots": {"realm_incoming_webhook_bots": []any{}},
	"realm_playgrounds":           {"realm_playgrounds": []any{}},
	"reminders":                   {"reminders": []any{}},
	"saved_snippets":              {"saved_snippets": []any{}},
	"scheduled_messages":          {"scheduled_messages": []any{}},
	"stop_words":                  {"stop_words": []any{}}, // search leaves none out
	"tenor":                       {"tenor_api_key": ""},
	"video_calls":                 {"has_google_meet_token": false, "has_webex_token": false, "has_zoom_token": false},

	"realm": {
		"development_environment":                        false,
		"jitsi_server_url":                               nil,
		"realm_available_video_chat_providers":           object{"disabled": object{"name": "None", "id": 0}},
		"realm_default_external_accounts":                people.Accounts,
		"realm_description":                              "",
		"realm_digest_emails_enabled":                    false,
		"realm_disallow_disposable_email_addresses":      false,
		"realm_emails_restricted_to_domains":             false,
		"realm_enable_spectator_access":                  false,
		"realm_jitsi_server_url":                         nil,
		"realm_mandatory_topics":                         false,
		"realm_moderation_request_channel_id":            -1,
		"realm_new_stream_announcements_stream_id":       -1,
		"realm_org_type":                                 0, // nobody said
		"realm_owner_full_content_access":                false,
		"realm_plan_type":                                1, // on one's own server
		"realm_push_notifications_enabled":               false,
		"realm_push_notifications_enabled_end_timestamp": nil,
		"realm_require_e2ee_push_notifications":          false,
		"realm_require_unique_names":                     false,
		"realm_signup_announcements_stream_id":           -1,
		"realm_video_chat_provider":                      0,
		"realm_waiting_period_threshold":                 0, // everyone is a full member at once
		"realm_want_advertise_in_communities_directory":  false,
		"realm_zulip_update_announcements_stream_id":     -1,
		"server_can_summarize_topics":                    false,
		"server_google_meet_app_internal":                false,
		"server_jitsi_server_url":                        nil,
		"server_web_public_streams_enabled":              false,
		"settings_send_digest_emails":                    false,
		"zulip_plan_is_not_limited":                      true,
		"realm_default_avatar_source":                    "J",
		"realm_default_code_block_language":              "",
		"realm_default_language":                         "en",
		"realm_enable_guest_user_dm_warning":             true,
		"realm_enable_guest_user_indicator":              true,
		"realm_inline_url_embed_preview":                 false,
		"realm_logo_source":                              "D",
		"realm_media_preview_size":                       100,
		"realm_name_changes_disabled":                    false,
		"realm_night_logo_source":                        "D",
		"realm_send_channel_events_messages":             false,
		"realm_send_welcome_emails":                      false,
		"realm_welcome_message_custom_text":              "",
		"server_inline_url_embed_preview":                false,
		"server_name_changes_disabled":                   false,
		"server_needs_upgrade":                           false,
	},
}

// organization adds the state about the organization and the server.
func organization(a *zulipapi.API, everyone *people.Service, live *events.Service, stored *files.Service) {
	a.Handle("update-realm", func(c *zulipapi.Call) (any, error) { return changeMessageSettings(a.Auth, c) })
	for kind, fields := range absent {
		live.State(kind, func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, _ events.Wishes, state map[string]any) error {
			for name, value := range fields {
				state[name] = value
			}
			if kind == "realm" {
				state["realm_bot_domain"] = everyone.Domain(c)
				return realm(ctx, tx, a.Auth, c, state, stored)
			}
			return nil
		})
	}
	live.Kind("realm", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		var value any
		switch c.Property {
		case "message_content_delete_limit_seconds", "message_edit_history_visibility_policy", "message_content_allowed_in_email_notifications", "message_retention_days":
			settings, err := messageSettings(ctx, tx)
			return []object{{"op": "update", "property": c.Property, "value": settings[c.Property]}}, err
		case "move_messages_within_stream_limit_seconds", "move_messages_between_streams_limit_seconds", "allow_message_editing", "message_content_edit_limit_seconds":
			settings, err := messageSettings(ctx, tx)
			return []object{{"op": "update_dict", "property": "default", "data": object{c.Property: settings[c.Property]}}}, err
		case "authentication_methods":
			methods, _, err := signIn(ctx, tx, a.Auth)
			if err != nil {
				return nil, err
			}
			value = methods
		case "presence_disabled":
			var off bool
			err := tx.QueryRow(ctx, "SELECT disabled FROM presence_settings").Scan(&off)
			return []map[string]any{{"op": "update", "property": c.Property, "value": off}}, err
		case "invite_required":
			needed, err := inviteRequired(ctx, tx)
			return []map[string]any{{"op": "update", "property": c.Property, "value": needed}}, err
		default:
			now, err := people.Permissions(ctx, tx)
			if err != nil || now[access.Permission(c.Property)] == nil {
				return nil, err // a newer server saved it
			}
			value = now[access.Permission(c.Property)]
		}
		return []map[string]any{{"op": "update_dict", "property": "default", "data": object{c.Property: value}}}, nil
	})
	live.Kind("restart", func(ctx context.Context, tx pgx.Tx, _ *events.Reader, _ events.Change) ([]map[string]any, error) {
		body := zulipapi.Versions()
		since, err := generation(ctx, tx)
		body["server_generation"] = since
		return []map[string]any{body}, err
	})
}

// generation is since when this version of the server runs.
func generation(ctx context.Context, tx pgx.Tx) (since int64, err error) {
	err = tx.QueryRow(ctx, "SELECT extract(epoch FROM since)::bigint FROM event_log").Scan(&since)
	return since, err
}

func realm(ctx context.Context, tx pgx.Tx, accounts *auth.Service, c *zulipapi.Call, state map[string]any, stored *files.Service) error {
	settings, err := messageSettings(ctx, tx)
	if err != nil {
		return err
	}
	for name, v := range settings {
		state["realm_"+name] = v
	}
	state["realm_allow_edit_history"] = settings["message_edit_history_visibility_policy"] != "none"
	permissions, err := people.Permissions(ctx, tx)
	if err != nil {
		return err
	}
	for name, value := range permissions {
		state["realm_"+string(name)] = value
	}
	// What older programs know instead of a permission. Other groups than these count
	// as all members, as in Zulip.
	policies, wildcards := map[string]int{}, map[string]int{}
	var nobody, all int64
	rows, err := tx.Query(ctx, "SELECT group_id, name FROM groups WHERE system")
	if err != nil {
		return err
	}
	var id int64
	var name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		data, err := json.Marshal(id)
		policies[string(data)] = map[string]int{"role:administrators": 2, "role:fullmembers": 3, "role:moderators": 4}[name]
		wildcards[string(data)] = map[string]int{"role:members": 2, "role:fullmembers": 3, "role:administrators": 5, "role:nobody": 6, "role:moderators": 7}[name]
		switch name {
		case "role:nobody":
			nobody = id
		case "role:everyone":
			all = id
		}
		return err
	}); err != nil {
		return err
	}
	for field, permission := range map[string]access.Permission{"realm_create_public_stream_policy": access.CreatePublicChannel, "realm_create_private_stream_policy": access.CreatePrivateChannel} {
		if state[field] = policies[string(permissions[permission])]; state[field] == 0 {
			state[field] = 1
		}
	}
	// This one has other numbers.
	state["realm_wildcard_mention_policy"] = 1
	if number := wildcards[string(permissions[access.MentionMany])]; number != 0 {
		state["realm_wildcard_mention_policy"] = number
	}
	state["realm_can_create_web_public_channel_group"], state["realm_create_web_public_stream_policy"] = nobody, 6 // nobody
	state["realm_can_access_all_users_group"] = all
	var off bool
	if err := tx.QueryRow(ctx, "SELECT disabled FROM presence_settings").Scan(&off); err != nil {
		return err
	}
	state["realm_presence_disabled"] = off
	state["server_presence_ping_interval_seconds"] = people.PresenceInterval
	state["server_presence_offline_threshold_seconds"] = people.PresenceOffline
	state["server_typing_started_expiry_period_milliseconds"] = messages.TypingExpires
	state["server_typing_started_wait_period_milliseconds"] = messages.TypingRepeats
	state["server_typing_stopped_wait_period_milliseconds"] = messages.TypingStops

	methods, passwords, err := signIn(ctx, tx, accounts)
	if err != nil {
		return err
	}
	state["realm_authentication_methods"] = methods
	state["realm_email_auth_enabled"], state["realm_password_auth_enabled"] = passwords, passwords
	if state["realm_invite_required"], err = inviteRequired(ctx, tx); err != nil {
		return err
	}
	var began *time.Time
	if err := tx.QueryRow(ctx, "SELECT min(created_at) FROM users WHERE server_bot IS NULL").Scan(&began); err != nil {
		return err
	}
	if began != nil {
		state["realm_date_created"] = began.Unix()
	}
	if state["server_generation"], err = generation(ctx, tx); err != nil {
		return err
	}

	site := accounts.Origin(c.Request)
	state["realm_url"], state["realm_uri"] = site, site
	state["realm_enable_read_receipts"] = true // W4 lets an administrator turn them off
	// W4 lets administrators choose these.
	state["realm_name"], state["realm_icon_url"], state["realm_icon_source"] = siteName, site+"/icon.svg", "U"
	state["realm_logo_url"], state["realm_night_logo_url"] = site+"/icon.svg", site+"/icon.svg"
	state["realm_email_changes_disabled"] = true // an administrator changes them
	state["max_bulk_subscription_messages"] = notices.MostPeople
	state["realm_topics_policy"], state["realm_empty_topic_display_name"] = "allow_empty_topic", messages.EmptyTopic
	path, _ := emojiData()
	state["server_emoji_data_url"] = site + path
	state["max_message_length"], state["max_topic_length"] = markup.MaxContent, messages.MaxTopic
	state["max_stream_name_length"], state["max_channel_folder_name_length"] = channels.MaxName, channels.MaxName
	state["max_stream_description_length"], state["max_channel_folder_description_length"] = channels.MaxDescription, channels.MaxDescription
	state["password_min_length"], state["password_max_length"], state["password_min_guesses"] = auth.MinPassword, auth.MaxPassword, 0
	state["max_avatar_file_size_mib"] = files.PersonMiB
	state["realm_avatar_changes_disabled"], state["server_avatar_changes_disabled"] = false, false
	state["max_file_upload_size_mib"] = stored.FileMiB()
	state["server_inline_image_preview"], state["realm_inline_image_preview"] = true, true
	state["server_thumbnail_formats"] = files.PreviewFormats()
	state["realm_upload_quota_mib"] = stored.UploadQuota()
	// Longer than any request waits.
	state["event_queue_longpoll_timeout_seconds"] = 90
	return nil
}

// signIn is how people can sign in, and whether they can with a password.
func signIn(ctx context.Context, tx pgx.Tx, accounts *auth.Service) (methods object, passwords bool, err error) {
	passwords, providers, err := accounts.SignInMethods(ctx, tx)
	some := len(providers) > 0
	// Zulip's own programs look for LDAP if passwords are off.
	return object{"Email": object{"enabled": passwords, "available": true}, "LDAP": object{"enabled": false, "available": false}, "OpenID Connect": object{"enabled": some, "available": some}}, passwords, err
}

// inviteRequired says whether only people with an invitation get an account. Those with
// an address in some domains can need none.
func inviteRequired(ctx context.Context, tx pgx.Tx) (needed bool, err error) {
	err = tx.QueryRow(ctx, "SELECT NOT EXISTS (SELECT FROM account_domains)").Scan(&needed)
	return needed, err
}

const siteName = "Whisperwell"

func messageSettings(ctx context.Context, tx pgx.Tx) (object, error) {
	var settings object
	err := tx.QueryRow(ctx, "SELECT to_jsonb(s)-'singleton' FROM message_settings s").Scan(&settings)
	if err == nil && settings["message_retention_days"] == nil {
		settings["message_retention_days"] = -1 // forever
	}
	return settings, err
}

func changeMessageSettings(accounts *auth.Service, c *zulipapi.Call) (any, error) {
	var in struct {
		MoveTopics   *people.Change      `json:"can_move_messages_between_topics_group"`
		MoveChannels *people.Change      `json:"can_move_messages_between_channels_group"`
		Resolve      *people.Change      `json:"can_resolve_topics_group"`
		Within       json.RawMessage     `json:"move_messages_within_stream_limit_seconds"`
		Between      json.RawMessage     `json:"move_messages_between_streams_limit_seconds"`
		Any          *people.Change      `json:"can_delete_any_message_group"`
		Own          *people.Change      `json:"can_delete_own_message_group"`
		Allow        *bool               `json:"allow_message_editing"`
		InEmails     *bool               `json:"message_content_allowed_in_email_notifications"`
		Policy       *string             `json:"message_edit_history_visibility_policy"`
		Edit         json.RawMessage     `json:"message_content_edit_limit_seconds"`
		Delete       json.RawMessage     `json:"message_content_delete_limit_seconds"`
		Retention    *channels.Retention `json:"message_retention_days"`
	}
	if err := people.Read(c, &in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	if !c.User.Administrator() {
		return nil, &zulipapi.Error{Code: "UNAUTHORIZED_PRINCIPAL", Message: "Must be an organization administrator"}
	}
	out := object{}
	err := accounts.Administer(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		for setting, change := range map[people.Setting]*people.Change{people.MoveTopics: in.MoveTopics, people.MoveChannels: in.MoveChannels, people.Resolve: in.Resolve, people.DeleteAnyMessage: in.Any, people.CanDeleteOwnMessage: in.Own} {
			if err := change.Check(setting); err != nil {
				return err
			}
			if _, err := people.ChangeSetting(ctx, tx, "permissions", "id", 1, setting, change); err != nil {
				return err
			}
		}
		values := object{}
		if in.Allow != nil {
			values["allow_message_editing"] = *in.Allow
		}
		if in.InEmails != nil {
			values["message_content_allowed_in_email_notifications"] = *in.InEmails
		}
		if in.Policy != nil {
			values["message_edit_history_visibility_policy"] = *in.Policy
		}
		for name, raw := range map[string]json.RawMessage{"move_messages_within_stream_limit_seconds": in.Within, "move_messages_between_streams_limit_seconds": in.Between, "message_content_edit_limit_seconds": in.Edit, "message_content_delete_limit_seconds": in.Delete} {
			if raw == nil {
				continue
			}
			var limit *int32
			if json.Unmarshal(raw, &limit) != nil || limit != nil && *limit < 1 {
				return zulipapi.Fail("Invalid time limit")
			}
			values[name] = limit
		}
		if in.Retention != nil {
			switch days := in.Retention.Days; {
			case u.Role != auth.Owner:
				return people.ErrOwnerOnly
			case in.Retention.Wrong != nil:
				return in.Retention.Wrong
			case days == nil:
				return channels.WrongDays("realm_default")
			case *days < 0:
				values["message_retention_days"] = nil
			default:
				values["message_retention_days"] = *days
			}
		}
		for name, value := range values {
			tag, err := tx.Exec(ctx, "UPDATE message_settings SET "+name+"=$1 WHERE "+name+" IS DISTINCT FROM $1", value)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				if name == "message_retention_days" {
					if out[name] = value; value == nil {
						out[name] = -1
					}
				}
				if _, err := tx.Exec(ctx, "SELECT tell_everyone('realm','update_dict',NULL,$1)", name); err != nil {
					return err
				}
			}
		}
		if in.Retention != nil {
			_, err := tx.Exec(ctx, "SELECT settle_retention()")
			return err
		}
		return nil
	})
	return out, err
}
