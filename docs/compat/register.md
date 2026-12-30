# What programs get when they register

Every field that Zulip's `POST /register` can have, and what we answer. A test
compares this page with the API's description and with a real answer of ours, so an
item that brings a field has to change its row.

- **The value:** it's as it is here.
- **None:** nobody can have or set this here yet, and that is Zulip's own way to say so.
- **Missing until …:** programs don't get the field before that item.
- **Left out:** no item brings it.

A field comes if the program asks for its type in `fetch_event_types`, or for no types.

| Field | Type | We answer |
|---|---|---|
| `alert_words` | `alert_words` | None: `[]` |
| `avatar_source` | `realm_user` | The value |
| `avatar_url` | `realm_user` | The value |
| `avatar_url_medium` | `realm_user` | The value |
| `can_create_private_streams` | `realm_user` | The value |
| `can_create_public_streams` | `realm_user` | The value |
| `can_create_streams` | `realm_user` | The value |
| `can_create_web_public_streams` | `realm_user` | The value |
| `can_invite_others_to_realm` | `realm_user` | The value |
| `can_subscribe_other_users` | - | Left out: Zulip doesn't send it either |
| `channel_folders` | `channel_folders` | The value |
| `cross_realm_bots` | `realm_user` | The value |
| `custom_profile_field_types` | `custom_profile_fields` | None: `{}` |
| `custom_profile_fields` | `custom_profile_fields` | None: `[]` |
| `delivery_email` | `realm_user` | The value |
| `demo_organization_scheduled_deletion_date` | `realm` | Left out: only for Zulip Cloud |
| `development_environment` | `realm` | None: `false` |
| `devices` | `device` | None: `{}` |
| `drafts` | `drafts` | None: `[]` |
| `email` | `realm_user` | The value |
| `event_queue_longpoll_timeout_seconds` | `realm` | The value |
| `full_name` | `realm_user` | The value |
| `gif_rating_policy_options` | `realm` | Left out: GIFs from other services |
| `giphy_api_key` | `giphy` | None: `""` |
| `has_google_meet_token` | `video_calls` | None: `false` |
| `has_webex_token` | `video_calls` | None: `false` |
| `has_zoom_token` | `video_calls` | None: `false` |
| `idle_queue_timeout_secs` | always | The value |
| `is_admin` | `realm_user` | The value |
| `is_guest` | `realm_user` | The value |
| `is_moderator` | `realm_user` | The value |
| `is_owner` | `realm_user` | The value |
| `jitsi_server_url` | `realm` | None: `null` |
| `klipy_api_key` | `klipy` | None: `""` |
| `last_event_id` | always | The value |
| `max_avatar_file_size_mib` | `realm` | Missing until U3 |
| `max_bulk_subscription_messages` | `realm` | Missing until W4 |
| `max_channel_folder_description_length` | `realm` | The value |
| `max_channel_folder_name_length` | `realm` | The value |
| `max_file_upload_size_mib` | `realm` | Missing until M8 |
| `max_icon_file_size_mib` | `realm` | Missing until W4 |
| `max_logo_file_size_mib` | `realm` | Missing until W4 |
| `max_message_id` | `message` | The value |
| `max_message_length` | `realm` | The value |
| `max_reminder_note_length` | `realm` | Missing until M10 |
| `max_stream_description_length` | `realm` | The value |
| `max_stream_name_length` | `realm` | The value |
| `max_topic_length` | `realm` | The value |
| `muted_topics` | `muted_topics` | None: `[]` |
| `muted_users` | `muted_users` | None: `[]` |
| `navigation_tour_video_url` | `onboarding_steps` | None: `null` |
| `navigation_views` | `navigation_views` | None: `[]` |
| `never_subscribed` | `subscription` | The value |
| `onboarding_steps` | `onboarding_steps` | None: `[]` |
| `password_max_length` | `realm` | The value |
| `password_min_guesses` | `realm` | The value |
| `password_min_length` | `realm` | The value |
| `presence_last_update_id` | `presence` | None: `-1` |
| `presences` | `presence` | None: `{}` |
| `queue_id` | always | The value |
| `realm_allow_edit_history` | `realm` | Missing until M6 |
| `realm_allow_message_editing` | `realm` | Missing until M6 |
| `realm_authentication_methods` | `realm` | The value |
| `realm_available_video_chat_providers` | `realm` | None: `{"disabled": {"id": 0, "name": "None"}}` |
| `realm_avatar_changes_disabled` | `realm` | Missing until U3 |
| `realm_billing` | `realm_billing` | Left out: only for Zulip Cloud |
| `realm_bot_domain` | `realm` | Missing until B1 |
| `realm_bots` | `realm_bot` | None: `[]` |
| `realm_can_access_all_users_group` | `realm` | The value |
| `realm_can_add_custom_emoji_group` | `realm` | Missing until M8 |
| `realm_can_add_subscribers_group` | `realm` | The value |
| `realm_can_create_bots_group` | `realm` | Missing until B1 |
| `realm_can_create_groups` | `realm` | The value |
| `realm_can_create_private_channel_group` | `realm` | The value |
| `realm_can_create_public_channel_group` | `realm` | The value |
| `realm_can_create_web_public_channel_group` | `realm` | The value |
| `realm_can_create_write_only_bots_group` | `realm` | Missing until B1 |
| `realm_can_delete_any_message_group` | `realm` | Missing until M6 |
| `realm_can_delete_own_message_group` | `realm` | Missing until M6 |
| `realm_can_invite_users_group` | `realm` | The value |
| `realm_can_manage_all_groups` | `realm` | The value |
| `realm_can_manage_billing_group` | `realm` | Left out: only for Zulip Cloud |
| `realm_can_mention_many_users_group` | `realm` | Missing until M3 |
| `realm_can_move_messages_between_channels_group` | `realm` | Missing until M6 |
| `realm_can_move_messages_between_topics_group` | `realm` | Missing until M6 |
| `realm_can_resolve_topics_group` | `realm` | Missing until M6 |
| `realm_can_set_delete_message_policy_group` | `realm` | The value |
| `realm_can_set_topics_policy_group` | `realm` | The value |
| `realm_can_summarize_topics_group` | `realm` | Left out: summaries by a language model |
| `realm_create_multiuse_invite_group` | `realm` | The value |
| `realm_create_private_stream_policy` | `realm` | The value |
| `realm_create_public_stream_policy` | `realm` | The value |
| `realm_create_web_public_stream_policy` | `realm` | The value |
| `realm_date_created` | `realm` | The value |
| `realm_default_avatar_source` | `realm` | Missing until U3 |
| `realm_default_code_block_language` | `realm` | Missing until M3 |
| `realm_default_external_accounts` | `realm` | Missing until U3 |
| `realm_default_language` | `realm` | Missing until W4 |
| `realm_default_stream_groups` | `default_stream_groups` | None: `[]` |
| `realm_default_streams` | `default_streams` | The value |
| `realm_description` | `realm` | None: `""` |
| `realm_digest_emails_enabled` | `realm` | None: `false` |
| `realm_digest_weekday` | `realm` | Left out: digests |
| `realm_direct_message_initiator_group` | `realm` | The value |
| `realm_direct_message_permission_group` | `realm` | The value |
| `realm_disallow_disposable_email_addresses` | `realm` | None: `false` |
| `realm_domains` | `realm_domains` | None: `[]` |
| `realm_email_auth_enabled` | `realm` | The value |
| `realm_email_changes_disabled` | `realm` | Missing until U3 |
| `realm_emails_restricted_to_domains` | `realm` | None: `false` |
| `realm_embedded_bots` | `realm_embedded_bots` | None: `[]` |
| `realm_emoji` | `realm_emoji` | None: `{}` |
| `realm_empty_topic_display_name` | `realm` | The value |
| `realm_enable_guest_user_dm_warning` | `realm` | Missing until W3 |
| `realm_enable_guest_user_indicator` | `realm` | Missing until W3 |
| `realm_enable_read_receipts` | `realm` | Missing until M5 |
| `realm_enable_spectator_access` | `realm` | None: `false` |
| `realm_filters` | `realm_filters` | None: `[]` |
| `realm_gif_rating_policy` | `realm` | Left out: GIFs from other services |
| `realm_icon_source` | `realm` | The value |
| `realm_icon_url` | `realm` | The value |
| `realm_incoming_webhook_bots` | `realm_incoming_webhook_bots` | None: `[]` |
| `realm_inline_image_preview` | `realm` | Missing until M3 |
| `realm_inline_url_embed_preview` | `realm` | Missing until M9 |
| `realm_invite_required` | `realm` | The value |
| `realm_jitsi_server_url` | `realm` | None: `null` |
| `realm_linkifiers` | `realm_linkifiers` | None: `[]` |
| `realm_logo_source` | `realm` | Missing until W4 |
| `realm_logo_url` | `realm` | Missing until W4 |
| `realm_mandatory_topics` | `realm` | None: `false` |
| `realm_media_preview_size` | `realm` | Missing until M3 |
| `realm_message_content_allowed_in_email_notifications` | `realm` | Missing until N1 |
| `realm_message_content_delete_limit_seconds` | `realm` | Missing until M6 |
| `realm_message_content_edit_limit_seconds` | `realm` | Missing until M6 |
| `realm_message_edit_history_visibility_policy` | `realm` | Missing until M6 |
| `realm_message_retention_days` | `realm` | None: `-1` |
| `realm_moderation_request_channel_id` | `realm` | None: `-1` |
| `realm_move_messages_between_streams_limit_seconds` | `realm` | Missing until M6 |
| `realm_move_messages_within_stream_limit_seconds` | `realm` | Missing until M6 |
| `realm_name` | `realm` | The value |
| `realm_name_changes_disabled` | `realm` | Missing until U3 |
| `realm_new_stream_announcements_stream_id` | `realm` | None: `-1` |
| `realm_night_logo_source` | `realm` | Missing until W4 |
| `realm_night_logo_url` | `realm` | Missing until W4 |
| `realm_non_active_users` | `realm_user` | The value |
| `realm_org_type` | `realm` | None: `0` |
| `realm_owner_full_content_access` | `realm` | None: `false` |
| `realm_password_auth_enabled` | `realm` | The value |
| `realm_plan_type` | `realm` | None: `1` |
| `realm_playgrounds` | `realm_playgrounds` | None: `[]` |
| `realm_presence_disabled` | `realm` | Missing until U3 |
| `realm_push_notifications_enabled` | `realm` | None: `false` |
| `realm_push_notifications_enabled_end_timestamp` | `realm` | None: `null` |
| `realm_require_e2ee_push_notifications` | `realm` | None: `false` |
| `realm_require_unique_names` | `realm` | None: `false` |
| `realm_send_channel_events_messages` | `realm` | Missing until W4 |
| `realm_send_welcome_emails` | `realm` | Missing until W4 |
| `realm_signup_announcements_stream_id` | `realm` | None: `-1` |
| `realm_topics_policy` | `realm` | The value |
| `realm_upload_quota_mib` | `realm` | Missing until M8 |
| `realm_uri` | `realm` | The value |
| `realm_url` | `realm` | The value |
| `realm_user_groups` | `realm_user_groups` | The value |
| `realm_user_settings_defaults` | `realm_user_settings_defaults` | Missing until U3 |
| `realm_users` | `realm_user` | The value |
| `realm_uuid` | `realm` | Missing until P3 |
| `realm_video_chat_provider` | `realm` | None: `0` |
| `realm_waiting_period_threshold` | `realm` | None: `0` |
| `realm_want_advertise_in_communities_directory` | `realm` | None: `false` |
| `realm_welcome_message_custom_text` | `realm` | Missing until W4 |
| `realm_wildcard_mention_policy` | `realm` | Missing until M3 |
| `realm_workplace_users_group` | `realm` | Left out: only for Zulip Cloud |
| `realm_zulip_update_announcements_stream_id` | `realm` | None: `-1` |
| `receives_typing_notifications` | - | Left out: Zulip doesn't send it either |
| `recent_private_conversations` | `recent_private_conversations` | Missing until M5 |
| `reminders` | `reminders` | None: `[]` |
| `saved_snippets` | `saved_snippets` | None: `[]` |
| `scheduled_messages` | `scheduled_messages` | None: `[]` |
| `server_avatar_changes_disabled` | `realm` | Missing until U3 |
| `server_can_summarize_topics` | `realm` | None: `false` |
| `server_emoji_data_url` | `realm` | Missing until M3 |
| `server_generation` | `realm` | The value |
| `server_google_meet_app_internal` | `realm` | None: `false` |
| `server_inline_image_preview` | `realm` | Missing until M3 |
| `server_inline_url_embed_preview` | `realm` | Missing until M9 |
| `server_jitsi_server_url` | `realm` | None: `null` |
| `server_max_deactivated_realm_deletion_days` | `realm` | Left out: only for Zulip Cloud |
| `server_min_deactivated_realm_deletion_days` | `realm` | Left out: only for Zulip Cloud |
| `server_name_changes_disabled` | `realm` | Missing until U3 |
| `server_needs_upgrade` | `realm` | Missing until L3 |
| `server_presence_offline_threshold_seconds` | `realm` | Missing until U3 |
| `server_presence_ping_interval_seconds` | `realm` | Missing until U3 |
| `server_report_message_types` | `realm` | Left out: no item has reports |
| `server_supported_permission_settings` | `realm` | Missing until W4 |
| `server_thumbnail_formats` | `realm` | Missing until M8 |
| `server_timestamp` | `presence` | The value |
| `server_typing_started_expiry_period_milliseconds` | `realm` | Missing until U3 |
| `server_typing_started_wait_period_milliseconds` | `realm` | Missing until U3 |
| `server_typing_stopped_wait_period_milliseconds` | `realm` | Missing until U3 |
| `server_web_public_streams_enabled` | `realm` | None: `false` |
| `settings_send_digest_emails` | `realm` | None: `false` |
| `starred_messages` | `starred_messages` | None: `[]` |
| `stop_words` | `stop_words` | Missing until M7 |
| `streams` | `stream` | The value |
| `subscriptions` | `subscription` | The value |
| `tenor_api_key` | `tenor` | None: `""` |
| `unread_msgs` | `update_message_flags` | Missing until M5 |
| `unsubscribed` | `subscription` | The value |
| `upgrade_text_for_wide_organization_logo` | `realm` | Left out: only for Zulip Cloud |
| `user_id` | `realm_user` | The value |
| `user_settings` | `user_settings` | Missing until U3 |
| `user_status` | `user_status` | None: `{}` |
| `user_topics` | `user_topic` | None: `[]` |
| `zulip_feature_level` | always | The value |
| `zulip_merge_base` | always | The value |
| `zulip_plan_is_not_limited` | `realm` | None: `true` |
| `zulip_version` | always | The value |
