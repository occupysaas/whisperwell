# Which of Zulip's operations work

Written by `api/extract.mjs`. Don't edit it: `api/built.txt` says what is built.

Whisperwell follows the API of the Zulip version in [upstream.md](../upstream.md).
1 of the 114 operations planned for 0.1.0 work. The others, and those left out,
answer 404 with the code `NOT_SUPPORTED`.

## Planned for 0.1.0

| Operation | Works | Item | Address |
|---|---|---|---|
| `POST /fetch_api_key` | not yet | U2 | `/api/v1` without signing in, `/json` for a session with the password again |
| `GET /events` | not yet | M4 | `/api/v1` and `/json` |
| `DELETE /events` | not yet | M4 | `/api/v1` and `/json` |
| `GET /get_stream_id` | not yet | M1 | `/api/v1` and `/json` |
| `POST /mark_all_as_read` | not yet | M5 | `/api/v1` and `/json` |
| `POST /mark_stream_as_read` | not yet | M5 | `/api/v1` and `/json` |
| `POST /mark_topic_as_read` | not yet | M5 | `/api/v1` and `/json` |
| `GET /attachments` | not yet | M8, W4 | `/api/v1` and `/json` |
| `DELETE /attachments/{attachment_id}` | not yet | M8 | `/api/v1` and `/json` |
| `POST /default_streams` | not yet | M1 | `/api/v1` and `/json` |
| `DELETE /default_streams` | not yet | M1 | `/api/v1` and `/json` |
| `GET /messages` | not yet | M2, M7 | `/api/v1` and `/json` |
| `POST /messages` | not yet | M2 | `/api/v1` and `/json` |
| `GET /messages/{message_id}/history` | not yet | M6 | `/api/v1` and `/json` |
| `POST /messages/flags` | not yet | M5 | `/api/v1` and `/json` |
| `POST /messages/flags/narrow` | not yet | M5 | `/api/v1` and `/json` |
| `POST /messages/render` | not yet | M3, W2 | `/api/v1` and `/json` |
| `POST /messages/{message_id}/reactions` | not yet | M8 | `/api/v1` and `/json` |
| `DELETE /messages/{message_id}/reactions` | not yet | M8 | `/api/v1` and `/json` |
| `GET /messages/{message_id}/read_receipts` | not yet | M5 | `/api/v1` and `/json` |
| `GET /messages/matches_narrow` | not yet | M7 | `/api/v1` and `/json` |
| `GET /messages/{message_id}` | not yet | M2 | `/api/v1` and `/json` |
| `PATCH /messages/{message_id}` | not yet | M6 | `/api/v1` and `/json` |
| `DELETE /messages/{message_id}` | not yet | M6 | `/api/v1` and `/json` |
| `POST /user_uploads` | not yet | M8 | `/api/v1` and `/json` |
| `GET /thumbnail/status/{realm_id_str}/{filename}` | not yet | M8 | `/api/v1` and `/json` |
| `GET /user_uploads/{realm_id_str}/{filename}` | not yet | M8 | `/api/v1` and `/json` |
| `GET /users` | not yet | U1 | `/api/v1` and `/json` |
| `POST /users` | not yet | U1 | `/api/v1` and `/json` |
| `POST /users/{user_id}/reactivate` | not yet | U1 | `/api/v1` and `/json` |
| `POST /users/{user_id}/status` | not yet | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id}/status` | not yet | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id_or_email}/presence` | not yet | U3 | `/api/v1` and `/json` |
| `GET /users/me` | not yet | U1 | `/api/v1` and `/json` |
| `DELETE /users/me` | not yet | U1 | `/api/v1` and `/json` |
| `POST /users/me/api_key/regenerate` | not yet | U2 | `/api/v1` with an API key |
| `GET /users/me/alert_words` | not yet | N1 | `/api/v1` and `/json` |
| `POST /users/me/alert_words` | not yet | N1 | `/api/v1` and `/json` |
| `DELETE /users/me/alert_words` | not yet | N1 | `/api/v1` and `/json` |
| `POST /users/me/presence` | not yet | U3 | `/api/v1` and `/json` |
| `PATCH /users/me/profile_data` | not yet | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/profile_data` | not yet | U3 | `/api/v1` and `/json` |
| `POST /users/me/status` | not yet | U3 | `/api/v1` and `/json` |
| `GET /users/me/{stream_id}/topics` | not yet | M2 | `/api/v1` and `/json` |
| `GET /users/me/subscriptions` | not yet | M1 | `/api/v1` and `/json` |
| `POST /users/me/subscriptions` | not yet | M1 | `/api/v1` and `/json` |
| `DELETE /users/me/subscriptions` | not yet | M1 | `/api/v1` and `/json` |
| `PATCH /users/me/subscriptions/muted_topics` | not yet | M5 | `/api/v1` and `/json` |
| `POST /user_topics` | not yet | M5 | `/api/v1` and `/json` |
| `POST /users/me/muted_users/{muted_user_id}` | not yet | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/muted_users/{muted_user_id}` | not yet | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id}/subscriptions/{stream_id}` | not yet | M1 | `/api/v1` and `/json` |
| `GET /users/{user_id}/channels` | not yet | M1 | `/api/v1` and `/json` |
| `POST /realm/emoji/{emoji_name}` | not yet | M8 | `/api/v1` and `/json` |
| `DELETE /realm/emoji/{emoji_name}` | not yet | M8 | `/api/v1` and `/json` |
| `GET /realm/emoji` | not yet | M8 | `/api/v1` and `/json` |
| `GET /realm/presence` | not yet | U3 | `/api/v1` and `/json` |
| `GET /realm/profile_fields` | not yet | U3 | `/api/v1` and `/json` |
| `PATCH /realm/profile_fields` | not yet | U3 | `/api/v1` and `/json` |
| `POST /realm/profile_fields` | not yet | U3 | `/api/v1` and `/json` |
| `PATCH /realm/profile_fields/{field_id}` | not yet | U3 | `/api/v1` and `/json` |
| `DELETE /realm/profile_fields/{field_id}` | not yet | U3 | `/api/v1` and `/json` |
| `PATCH /realm/user_settings_defaults` | not yet | U3 | `/api/v1` and `/json` |
| `POST /users/me/avatar` | not yet | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/avatar` | not yet | U3 | `/api/v1` and `/json` |
| `POST /users/me/subscriptions/properties` | not yet | M1 | `/api/v1` and `/json` |
| `PATCH /users/me/subscriptions/{stream_id}` | not yet | M1 | `/api/v1` and `/json` |
| `GET /users/{email}` | not yet | U1 | `/api/v1` and `/json` |
| `PATCH /users/{email}` | not yet | U1 | `/api/v1` and `/json` |
| `GET /users/{user_id}` | not yet | U1 | `/api/v1` and `/json` |
| `PATCH /users/{user_id}` | not yet | U1 | `/api/v1` and `/json` |
| `DELETE /users/{user_id}` | not yet | U1 | `/api/v1` and `/json` |
| `GET /realm/linkifiers` | not yet | M3 | `/api/v1` and `/json` |
| `PATCH /realm/linkifiers` | not yet | M3 | `/api/v1` and `/json` |
| `POST /realm/filters` | not yet | M3 | `/api/v1` and `/json` |
| `DELETE /realm/filters/{filter_id}` | not yet | M3 | `/api/v1` and `/json` |
| `PATCH /realm/filters/{filter_id}` | not yet | M3 | `/api/v1` and `/json` |
| `DELETE /export/realm/{export_id}` | not yet | D1 | `/api/v1` and `/json` |
| `GET /export/realm` | not yet | D1 | `/api/v1` and `/json` |
| `POST /export/realm` | not yet | D1 | `/api/v1` and `/json` |
| `GET /export/realm/consents` | not yet | D1 | `/api/v1` and `/json` |
| `GET /invites` | not yet | U1 | `/api/v1` and `/json` |
| `POST /invites` | not yet | U1 | `/api/v1` and `/json` |
| `POST /invites/multiuse` | not yet | U1 | `/api/v1` and `/json` |
| `DELETE /invites/{invite_id}` | not yet | U1 | `/api/v1` and `/json` |
| `DELETE /invites/multiuse/{invite_id}` | not yet | U1 | `/api/v1` and `/json` |
| `POST /invites/{invite_id}/resend` | not yet | U1 | `/api/v1` and `/json` |
| `POST /register` | not yet | M4, W1 | `/api/v1` and `/json` |
| `GET /server_settings` | yes | F4 | `/api/v1` without signing in |
| `PATCH /settings` | not yet | U3, W4 | `/api/v1` and `/json` |
| `GET /streams/{stream_id}/members` | not yet | M1 | `/api/v1` and `/json` |
| `GET /streams` | not yet | M1 | `/api/v1` and `/json` |
| `GET /streams/{stream_id}` | not yet | M1 | `/api/v1` and `/json` |
| `DELETE /streams/{stream_id}` | not yet | M1 | `/api/v1` and `/json` |
| `PATCH /streams/{stream_id}` | not yet | M1 | `/api/v1` and `/json` |
| `POST /streams/{stream_id}/delete_topic` | not yet | M6 | `/api/v1` and `/json` |
| `POST /typing` | not yet | M4 | `/api/v1` and `/json` |
| `POST /messages/{message_id}/typing` | not yet | M4 | `/api/v1` and `/json` |
| `POST /channels/create` | not yet | M1 | `/api/v1` and `/json` |
| `POST /user_groups/create` | not yet | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/members` | not yet | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/members` | not yet | U1 | `/api/v1` and `/json` |
| `PATCH /user_groups/{user_group_id}` | not yet | U1 | `/api/v1` and `/json` |
| `GET /user_groups` | not yet | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/subgroups` | not yet | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/subgroups` | not yet | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/members/{user_id}` | not yet | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/deactivate` | not yet | U1 | `/api/v1` and `/json` |
| `POST /channel_folders/create` | not yet | M1 | `/api/v1` and `/json` |
| `GET /channel_folders` | not yet | M1 | `/api/v1` and `/json` |
| `PATCH /channel_folders` | not yet | M1 | `/api/v1` and `/json` |
| `PATCH /channel_folders/{channel_folder_id}` | not yet | M1 | `/api/v1` and `/json` |
| `GET /bots/{bot_id}/api_key` | not yet | B1 | `/api/v1` and `/json` |
| `POST /bots/{bot_id}/api_key/regenerate` | not yet | B1 | `/api/v1` and `/json` |

## Left out

| Operation | Why |
|---|---|
| `POST /jwt/fetch_api_key` | JWT sign-in isn't planned |
| `POST /dev_fetch_api_key` | for development only, never on a real server |
| `GET /dev_list_users` | for development only, never on a real server |
| `GET /bot_storage` | for Zulip's own bots that run on the server |
| `PUT /bot_storage` | for Zulip's own bots that run on the server |
| `DELETE /bot_storage` | for Zulip's own bots that run on the server |
| `GET /drafts` | M10, after 0.1.0 |
| `POST /drafts` | M10, after 0.1.0 |
| `PATCH /drafts/{draft_id}` | M10, after 0.1.0 |
| `DELETE /drafts/{draft_id}` | M10, after 0.1.0 |
| `GET /navigation_views` | W3 leaves out custom layouts |
| `POST /navigation_views` | W3 leaves out custom layouts |
| `PATCH /navigation_views/{fragment}` | W3 leaves out custom layouts |
| `DELETE /navigation_views/{fragment}` | W3 leaves out custom layouts |
| `GET /saved_snippets` | M10, after 0.1.0 |
| `POST /saved_snippets` | M10, after 0.1.0 |
| `PATCH /saved_snippets/{saved_snippet_id}` | M10, after 0.1.0 |
| `DELETE /saved_snippets/{saved_snippet_id}` | M10, after 0.1.0 |
| `GET /reminders` | M10, after 0.1.0 |
| `POST /reminders` | M10, after 0.1.0 |
| `DELETE /reminders/{reminder_id}` | M10, after 0.1.0 |
| `GET /scheduled_messages` | M10, after 0.1.0 |
| `POST /scheduled_messages` | M10, after 0.1.0 |
| `PATCH /scheduled_messages/{scheduled_message_id}` | M10, after 0.1.0 |
| `DELETE /scheduled_messages/{scheduled_message_id}` | M10, after 0.1.0 |
| `POST /messages/{message_id}/report` | no item asks for it |
| `POST /mobile_push/test_notification` | P3, after 0.1.0 |
| `POST /mobile_push/e2ee/test_notification` | P3, after 0.1.0 |
| `POST /mobile_push/register` | P3, after 0.1.0 |
| `POST /remotes/push/e2ee/register` | P3, after 0.1.0 |
| `POST /register_client_device` | P3, after 0.1.0 |
| `POST /remove_client_device` | P3, after 0.1.0 |
| `POST /users/me/apns_device_token` | P3, after 0.1.0 |
| `DELETE /users/me/apns_device_token` | P3, after 0.1.0 |
| `POST /users/me/android_gcm_reg_id` | P3, after 0.1.0 |
| `DELETE /users/me/android_gcm_reg_id` | P3, after 0.1.0 |
| `GET /realm/domains` | our sign-in settings decide this |
| `POST /realm/domains` | our sign-in settings decide this |
| `PATCH /realm/domains/{domain}` | our sign-in settings decide this |
| `DELETE /realm/domains/{domain}` | our sign-in settings decide this |
| `POST /realm/deactivate` | no item asks for it |
| `POST /realm/playgrounds` | no item asks for it |
| `DELETE /realm/playgrounds/{playground_id}` | no item asks for it |
| `POST /realm/test_welcome_bot_custom_message` | no item asks for it |
| `GET /streams/{stream_id}/email_address` | no item asks for it |
| `POST /real-time` | only documents something |
| `POST /rest-error-handling` | only documents something |
| `POST /zulip-outgoing-webhook` | only documents something |
| `GET /calls/bigbluebutton/create` | B4, after 0.1.0 |
| `POST /calls/nextcloud_talk/create` | B4, after 0.1.0 |
| `POST /calls/webex/create` | B4, after 0.1.0 |
| `POST /calls/google_meet/create` | B4, after 0.1.0 |
| `POST /calls/constructorgroups/create` | B4, after 0.1.0 |
