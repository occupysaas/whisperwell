// Adapted from Zulip: zerver/models/users.py and zerver/views/user_settings.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go validation and sparse PostgreSQL storage.

package people

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

type preference struct {
	initial   any // The JSON type is also the type of the setting.
	allowed   func(any) bool
	protected bool
}

func choices(values ...any) func(any) bool {
	return func(v any) bool { return slices.Contains(values, v) }
}

func between(low, high float64) func(any) bool {
	return func(v any) bool { n := v.(float64); return n >= low && n <= high && n == float64(int(n)) }
}

func zone(v any) bool {
	name := v.(string)
	if name == "" || name == "Local" || len(name) > 40 {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// The names of Zulip's sounds. N1 brings sounds of our own for them.
var sounds = []string{"ascend", "beep_boop", "bink", "bright", "brlip", "chime", "deep tom", "ding", "double tap", "down", "dry bongos", "dutdut", "fast ascend", "flute", "friendly", "kick roll", "loud tintong", "metallic snare", "pan", "shaker", "simple", "stairs", "subtle", "swish", "tintong", "up", "wood block", "zaping", "zing", "zulip"}

func sound(v any) bool         { return v == "none" || slices.Contains(sounds, v.(string)) }
func knownLanguage(v any) bool { return mail.Known(v.(string)) }

var settings = map[string]preference{
	"allow_private_data_export":                           {false, nil, true},
	"automatically_follow_topics_policy":                  {3.0, choices(1.0, 2.0, 3.0, 4.0), false},
	"automatically_follow_topics_where_mentioned":         {true, nil, false},
	"automatically_unmute_topics_in_muted_streams_policy": {2.0, choices(1.0, 2.0, 3.0, 4.0), false},
	"color_scheme":                                {1.0, choices(1.0, 2.0, 3.0), false},
	"default_language":                            {"en", knownLanguage, false},
	"demote_inactive_streams":                     {1.0, choices(1.0, 2.0, 3.0), false},
	"desktop_icon_count_display":                  {1.0, choices(1.0, 2.0, 3.0, 4.0), false},
	"display_emoji_reaction_users":                {true, nil, false},
	"email_address_visibility":                    {3.0, choices(1.0, 2.0, 3.0, 4.0, 5.0), true},
	"email_notifications_batching_period_seconds": {120.0, between(1, 604800), false},
	"emojiset":                                       {"google", choices("google", "twitter", "text"), false},
	"enable_desktop_notifications":                   {true, nil, false},
	"enable_digest_emails":                           {true, nil, true},
	"enable_drafts_synchronization":                  {true, nil, false},
	"enable_followed_topic_audible_notifications":    {true, nil, false},
	"enable_followed_topic_desktop_notifications":    {true, nil, false},
	"enable_followed_topic_email_notifications":      {true, nil, false},
	"enable_followed_topic_push_notifications":       {true, nil, false},
	"enable_followed_topic_wildcard_mentions_notify": {true, nil, false},
	"enable_login_emails":                            {true, nil, true},
	"enable_marketing_emails":                        {true, nil, true},
	"enable_offline_email_notifications":             {true, nil, false},
	"enable_offline_push_notifications":              {true, nil, false},
	"enable_online_push_notifications":               {true, nil, false},
	"enable_sounds":                                  {true, nil, false},
	"enable_stream_audible_notifications":            {false, nil, false},
	"enable_stream_desktop_notifications":            {false, nil, false},
	"enable_stream_email_notifications":              {false, nil, false},
	"enable_stream_push_notifications":               {false, nil, false},
	"enter_sends":                                    {false, nil, false},
	"fluid_layout_width":                             {false, nil, false},
	"hide_ai_features":                               {false, nil, false},
	"high_contrast_mode":                             {false, nil, false},
	"left_side_userlist":                             {false, nil, false},
	"message_content_in_email_notifications":         {true, nil, false},
	"notification_sound":                             {"zulip", sound, false},
	"pm_content_in_desktop_notifications":            {true, nil, false},
	"presence_enabled":                               {true, nil, true},
	"realm_name_in_email_notifications_policy":       {1.0, choices(1.0, 2.0, 3.0), false},
	"receives_typing_notifications":                  {true, nil, false},
	"resolved_topic_notice_auto_read_policy":         {"except_followed", choices("always", "except_followed", "never"), false},
	"send_private_typing_notifications":              {true, nil, true},
	"send_read_receipts":                             {true, nil, true},
	"send_stream_typing_notifications":               {true, nil, true},
	"starred_message_counts":                         {true, nil, false},
	"timezone":                                       {"", zone, true},
	"translate_emoticons":                            {false, nil, false},
	"twenty_four_hour_time":                          {false, nil, false},
	"user_list_style":                                {3.0, choices(1.0, 2.0, 3.0), false},
	"web_animate_image_previews":                     {"on_hover", choices("always", "on_hover", "never"), false},
	"web_channel_default_view":                       {1.0, choices(1.0, 2.0, 4.0), false},
	"web_escape_navigates_to_home_view":              {true, nil, false},
	"web_font_size_px":                               {16.0, between(0, 32767), false},
	"web_home_view":                                  {"inbox", choices("recent", "inbox", "all_messages"), false},
	"web_inbox_show_channel_folders":                 {true, nil, false},
	"web_left_sidebar_show_channel_folders":          {true, nil, false},
	"web_left_sidebar_unreads_count_summary":         {true, nil, false},
	"web_line_height_percent":                        {140.0, between(0, 32767), false},
	"web_mark_read_on_scroll_policy":                 {1.0, choices(1.0, 2.0, 3.0), false},
	"web_navigate_to_sent_message":                   {true, nil, false},
	"web_stream_unreads_count_display_policy":        {2.0, choices(1.0, 2.0, 3.0), false},
	"web_suggest_update_timezone":                    {true, nil, false},
	"wildcard_mentions_notify":                       {true, nil, false},
}

func (d preference) valid(v any) bool {
	return reflect.TypeOf(v) == reflect.TypeOf(d.initial) && (d.allowed == nil || d.allowed(v))
}

type targets struct {
	Users  []int64 `json:"user_ids"`
	Groups []int64 `json:"group_ids"`
	Skip   *bool   `json:"skip_if_already_edited"`
}

func (t targets) people(ctx context.Context, tx pgx.Tx) ([]int64, error) {
	if err := checkGroups(ctx, tx, t.Groups); err != nil {
		return nil, err
	}
	var invalid *int64
	err := tx.QueryRow(ctx, `SELECT (SELECT id FROM unnest($1::bigint[]) AS id
        WHERE NOT EXISTS (SELECT FROM users WHERE user_id=id AND server_bot IS NULL) LIMIT 1)`, t.Users).Scan(&invalid)
	if err != nil {
		return nil, err
	}
	if invalid != nil {
		return nil, zulipapi.Fail(fmt.Sprintf("Invalid user ID: %d", *invalid))
	}
	// group_people includes system groups, but omits inactive accounts.
	rows, err := tx.Query(ctx, `WITH RECURSIVE wanted(id) AS (
        SELECT unnest($2::bigint[])
        UNION SELECT link.inside FROM wanted w JOIN group_groups link ON link.group_id=w.id
            JOIN groups g ON g.group_id=link.inside WHERE NOT g.deactivated
    ), members AS (
        SELECT user_id FROM group_people JOIN wanted ON group_id=id
        UNION SELECT user_id FROM group_members JOIN wanted ON group_id=id
    )
    SELECT user_id FROM users WHERE bot_type IS NULL AND
        (user_id=ANY($1) OR user_id IN (SELECT user_id FROM members)) ORDER BY user_id`, t.Users, t.Groups)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *Service) changeSettings(c *zulipapi.Call, defaults bool) (any, error) {
	var input map[string]json.RawMessage
	if err := c.Read(&input); err != nil {
		return nil, err
	}
	if input["email"] != nil || input["old_password"] != nil || input["new_password"] != nil {
		return nil, zulipapi.Fail("Email and password changes are not supported by this endpoint.")
	}
	var target targets
	bulk := input["target_users"] != nil
	if (bulk || defaults) && !c.User.Administrator() {
		return nil, errAdminOnly
	}
	if bulk {
		if json.Unmarshal(input["target_users"], &target) != nil || target.Skip == nil {
			return nil, zulipapi.Fail("Invalid target_users")
		}
		if len(target.Users)+len(target.Groups) == 0 {
			return nil, zulipapi.Fail("Either user_ids or group_ids must be provided.")
		}
		delete(input, "target_users")
	}
	var name string
	if raw := input["full_name"]; raw != nil {
		if bulk {
			return nil, zulipapi.Fail("Cannot change this setting for other users.")
		}
		if err := json.Unmarshal(raw, &name); err != nil {
			return nil, err
		}
		var problem string
		name, problem = auth.CheckName(name)
		if problem != "" {
			return nil, zulipapi.Fail(problem)
		}
		delete(input, "full_name")
	}
	patch := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(input)) {
		d, ok := settings[k]
		if bulk && d.protected {
			return nil, zulipapi.Fail("Cannot change this setting for other users.")
		}
		var v any
		if !ok || json.Unmarshal(input[k], &v) != nil || !d.valid(v) {
			switch k {
			case "timezone":
				return nil, zulipapi.Fail("Invalid timezone: Value error, Not a recognized time zone")
			case "notification_sound":
				return nil, zulipapi.Fail(fmt.Sprintf("Invalid notification sound '%v'", v))
			case "email_notifications_batching_period_seconds":
				return nil, zulipapi.Fail(fmt.Sprintf("Invalid email batching period: %v seconds", v))
			case "web_home_view", "emojiset":
				return nil, zulipapi.Fail("Invalid " + k + ": Value error, Not in the list of possible values")
			}
			return nil, zulipapi.Fail("Invalid " + k)
		}
		if k == "timezone" && v == "America/Montreal" {
			v = "America/Toronto"
		}
		patch[k] = v
	}
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if (defaults || bulk) && !u.Administrator() {
			return errAdminOnly
		}
		if u.BotType != 0 {
			return errNotAllowed
		}
		if defaults {
			return saveSettings(ctx, tx, nil, patch, false, true)
		}
		ids := []int64{u.ID}
		if bulk {
			var err error
			ids, err = target.people(ctx, tx)
			if err != nil || len(ids) == 0 {
				return err
			}
		}
		if name != "" && name != u.DisplayName {
			if _, err := tx.Exec(ctx, "UPDATE users SET display_name=$2 WHERE user_id=$1", u.ID, name); err != nil {
				return err
			}
		}
		return saveSettings(ctx, tx, ids, patch, bulk && *target.Skip, bulk)
	})
}

// stored is what someone chose, or what new people get if there is no ID.
type stored struct {
	id     int64
	values map[string]any
	edited []string
}

func storedSettings(ctx context.Context, tx pgx.Tx, ids []int64, lock bool) ([]stored, error) {
	sql := `SELECT user_id,settings || jsonb_build_object('email_address_visibility',email_visibility,
		'default_language',coalesce(language,'en'),'timezone',time_zone),edited_settings FROM users WHERE user_id=ANY($1) ORDER BY user_id`
	args := []any{ids}
	if ids == nil {
		sql = "SELECT 0::bigint,settings || jsonb_build_object('email_address_visibility',email_visibility),'{}'::text[] FROM user_defaults"
		args = nil
	}
	if lock {
		sql += " FOR NO KEY UPDATE"
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (s stored, err error) {
		err = row.Scan(&s.id, &s.values, &s.edited)
		return s, err
	})
}

// saveSettings changes the settings of these people, or what new people get if ids is nil.
func saveSettings(ctx context.Context, tx pgx.Tx, ids []int64, patch map[string]any, skip, admin bool) error {
	all, err := storedSettings(ctx, tx, ids, true)
	if err != nil {
		return err
	}
	var people []int64
	var values, before, after []map[string]any
	var edited []string // one list in JSON for each person
	hear := map[string][]int64{}
	for _, one := range all {
		old, new := map[string]any{"id": one.id}, map[string]any{"id": one.id}
		for k, v := range patch {
			previous, ok := one.values[k]
			if !ok {
				previous = settings[k].initial
			}
			if previous == v || skip && slices.Contains(one.edited, k) {
				continue
			}
			old[k], new[k] = previous, v
			if v == settings[k].initial {
				delete(one.values, k)
			} else {
				one.values[k] = v
			}
			if !admin && !slices.Contains(one.edited, k) {
				one.edited = append(one.edited, k)
			}
			hear[k] = append(hear[k], one.id)
		}
		if len(new) == 1 {
			continue
		}
		for _, k := range []string{"email_address_visibility", "default_language", "timezone"} {
			delete(one.values, k)
		}
		list, _ := json.Marshal(one.edited)
		people, values, edited = append(people, one.id), append(values, one.values), append(edited, string(list))
		before, after = append(before, old), append(after, new)
	}
	if len(people) == 0 {
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(hear)) {
		data, _ := json.Marshal(patch[k])
		if ids == nil {
			_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_user_settings_defaults','update',NULL,$1,$2)", k, string(data))
		} else if k != "default_language" { // the database tells that, also for the language page
			_, err = tx.Exec(ctx, "INSERT INTO events(kind,op,people,property,note) VALUES ('user_settings','update',$1,$2,$3)", hear[k], k, string(data))
		}
		if err != nil {
			return err
		}
	}
	if admin {
		kind := "user_settings"
		if ids == nil {
			kind = "user_defaults"
		}
		if _, err = tx.Exec(ctx, `SELECT append_audit('people',$1,'UPDATE',b,a,NULL,NULL) FROM unnest($2::jsonb[],$3::jsonb[]) AS c(b,a)`, kind, before, after); err != nil {
			return err
		}
	}
	if ids == nil {
		_, err = tx.Exec(ctx, "UPDATE user_defaults SET settings=$1,email_visibility=coalesce($2,email_visibility)", values[0], after[0]["email_address_visibility"])
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE users u SET settings=c.settings,edited_settings=ARRAY(SELECT jsonb_array_elements_text(c.edited)),
			email_visibility=coalesce((c.changed->>'email_address_visibility')::smallint,email_visibility),
			language=coalesce(c.changed->>'default_language',language),time_zone=coalesce(c.changed->>'timezone',time_zone)
		FROM unnest($1::bigint[],$2::jsonb[],$3::jsonb[],$4::jsonb[]) AS c(id,settings,edited,changed) WHERE user_id=c.id`, people, values, edited, after)
	return err
}
