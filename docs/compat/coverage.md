# Which of Zulip's operations work

Written by `api/extract.mjs`. Don't edit it: `api/built.txt` says what is built.

Whisperwell follows the API of the Zulip version in [upstream.md](../upstream.md).
131 of the 131 operations planned so far work. The others, and those left out,
answer 404 with the code `NOT_SUPPORTED`.

## Planned

| Operation | Works | Item | Address |
|---|---|---|---|
| `POST /fetch_api_key` | yes | U2 | `/api/v1` without signing in, `/json` for a session with the password again |
| `GET /events` | yes | M4 | `/api/v1` and `/json` |
| `DELETE /events` | yes | M4 | `/api/v1` and `/json` |
| `GET /get_stream_id` | yes | M1 | `/api/v1` and `/json` |
| `POST /mark_all_as_read` | yes | M5 | `/api/v1` and `/json` |
| `POST /mark_stream_as_read` | yes | M5 | `/api/v1` and `/json` |
| `POST /mark_topic_as_read` | yes | M5 | `/api/v1` and `/json` |
| `GET /attachments` | yes | M8, W4 | `/api/v1` and `/json` |
| `DELETE /attachments/{attachment_id}` | yes | M8 | `/api/v1` and `/json` |
| `GET /drafts` | yes | M10 | `/api/v1` and `/json` |
| `POST /drafts` | yes | M10 | `/api/v1` and `/json` |
| `PATCH /drafts/{draft_id}` | yes | M10 | `/api/v1` and `/json` |
| `DELETE /drafts/{draft_id}` | yes | M10 | `/api/v1` and `/json` |
| `GET /reminders` | yes | M10 | `/api/v1` and `/json` |
| `POST /reminders` | yes | M10 | `/api/v1` and `/json` |
| `DELETE /reminders/{reminder_id}` | yes | M10 | `/api/v1` and `/json` |
| `GET /scheduled_messages` | yes | M10 | `/api/v1` and `/json` |
| `POST /scheduled_messages` | yes | M10 | `/api/v1` and `/json` |
| `PATCH /scheduled_messages/{scheduled_message_id}` | yes | M10 | `/api/v1` and `/json` |
| `DELETE /scheduled_messages/{scheduled_message_id}` | yes | M10 | `/api/v1` and `/json` |
| `POST /default_streams` | yes | M1 | `/api/v1` and `/json` |
| `DELETE /default_streams` | yes | M1 | `/api/v1` and `/json` |
| `GET /messages` | yes | M2, M7 | `/api/v1` and `/json` |
| `POST /messages` | yes | M2 | `/api/v1` and `/json` |
| `GET /messages/{message_id}/history` | yes | M6 | `/api/v1` and `/json` |
| `POST /messages/flags` | yes | M5 | `/api/v1` and `/json` |
| `POST /messages/flags/narrow` | yes | M5 | `/api/v1` and `/json` |
| `POST /messages/render` | yes | M3, W2 | `/api/v1` and `/json` |
| `POST /messages/{message_id}/reactions` | yes | M8 | `/api/v1` and `/json` |
| `DELETE /messages/{message_id}/reactions` | yes | M8 | `/api/v1` and `/json` |
| `GET /messages/{message_id}/read_receipts` | yes | M5 | `/api/v1` and `/json` |
| `GET /messages/matches_narrow` | yes | M7 | `/api/v1` and `/json` |
| `GET /messages/{message_id}` | yes | M2 | `/api/v1` and `/json` |
| `PATCH /messages/{message_id}` | yes | M6 | `/api/v1` and `/json` |
| `DELETE /messages/{message_id}` | yes | M6 | `/api/v1` and `/json` |
| `POST /user_uploads` | yes | M8 | `/api/v1` and `/json` |
| `GET /thumbnail/status/{realm_id_str}/{filename}` | yes | M8 | `/api/v1` and `/json` |
| `GET /user_uploads/{realm_id_str}/{filename}` | yes | M8 | `/api/v1` and `/json` |
| `GET /users` | yes | U1 | `/api/v1` and `/json` |
| `POST /users` | yes | U1 | `/api/v1` and `/json` |
| `POST /users/{user_id}/reactivate` | yes | U1 | `/api/v1` and `/json` |
| `POST /users/{user_id}/status` | yes | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id}/status` | yes | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id_or_email}/presence` | yes | U3 | `/api/v1` and `/json` |
| `GET /users/me` | yes | U1 | `/api/v1` and `/json` |
| `DELETE /users/me` | yes | U1 | `/api/v1` and `/json` |
| `POST /users/me/api_key/regenerate` | yes | U2 | `/api/v1` with an API key |
| `GET /users/me/alert_words` | yes | N1 | `/api/v1` and `/json` |
| `POST /users/me/alert_words` | yes | N1 | `/api/v1` and `/json` |
| `DELETE /users/me/alert_words` | yes | N1 | `/api/v1` and `/json` |
| `POST /users/me/presence` | yes | U3 | `/api/v1` and `/json` |
| `PATCH /users/me/profile_data` | yes | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/profile_data` | yes | U3 | `/api/v1` and `/json` |
| `POST /users/me/status` | yes | U3 | `/api/v1` and `/json` |
| `GET /users/me/{stream_id}/topics` | yes | M2 | `/api/v1` and `/json` |
| `GET /users/me/subscriptions` | yes | M1 | `/api/v1` and `/json` |
| `POST /users/me/subscriptions` | yes | M1 | `/api/v1` and `/json` |
| `DELETE /users/me/subscriptions` | yes | M1 | `/api/v1` and `/json` |
| `PATCH /users/me/subscriptions/muted_topics` | yes | M5 | `/api/v1` and `/json` |
| `POST /user_topics` | yes | M5 | `/api/v1` and `/json` |
| `POST /users/me/muted_users/{muted_user_id}` | yes | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/muted_users/{muted_user_id}` | yes | U3 | `/api/v1` and `/json` |
| `GET /users/{user_id}/subscriptions/{stream_id}` | yes | M1 | `/api/v1` and `/json` |
| `GET /users/{user_id}/channels` | yes | M1 | `/api/v1` and `/json` |
| `POST /realm/emoji/{emoji_name}` | yes | M8 | `/api/v1` and `/json` |
| `DELETE /realm/emoji/{emoji_name}` | yes | M8 | `/api/v1` and `/json` |
| `GET /realm/emoji` | yes | M8 | `/api/v1` and `/json` |
| `GET /realm/presence` | yes | U3 | `/api/v1` and `/json` |
| `GET /realm/profile_fields` | yes | U3 | `/api/v1` and `/json` |
| `PATCH /realm/profile_fields` | yes | U3 | `/api/v1` and `/json` |
| `POST /realm/profile_fields` | yes | U3 | `/api/v1` and `/json` |
| `PATCH /realm/profile_fields/{field_id}` | yes | U3 | `/api/v1` and `/json` |
| `DELETE /realm/profile_fields/{field_id}` | yes | U3 | `/api/v1` and `/json` |
| `POST /submessage` | yes | M3 | `/api/v1` and `/json` |
| `PATCH /realm` | yes | M6 | `/api/v1` and `/json` |
| `PATCH /realm/user_settings_defaults` | yes | U3 | `/api/v1` and `/json` |
| `POST /users/me/avatar` | yes | U3 | `/api/v1` and `/json` |
| `DELETE /users/me/avatar` | yes | U3 | `/api/v1` and `/json` |
| `POST /users/me/subscriptions/properties` | yes | M1 | `/api/v1` and `/json` |
| `PATCH /users/me/subscriptions/{stream_id}` | yes | M1 | `/api/v1` and `/json` |
| `GET /users/{email}` | yes | U1 | `/api/v1` and `/json` |
| `PATCH /users/{email}` | yes | U1 | `/api/v1` and `/json` |
| `GET /users/{user_id}` | yes | U1 | `/api/v1` and `/json` |
| `PATCH /users/{user_id}` | yes | U1 | `/api/v1` and `/json` |
| `DELETE /users/{user_id}` | yes | U1 | `/api/v1` and `/json` |
| `GET /realm/linkifiers` | yes | M3 | `/api/v1` and `/json` |
| `PATCH /realm/linkifiers` | yes | M3 | `/api/v1` and `/json` |
| `POST /realm/filters` | yes | M3 | `/api/v1` and `/json` |
| `DELETE /realm/filters/{filter_id}` | yes | M3 | `/api/v1` and `/json` |
| `PATCH /realm/filters/{filter_id}` | yes | M3 | `/api/v1` and `/json` |
| `DELETE /export/realm/{export_id}` | yes | D1 | `/api/v1` and `/json` |
| `GET /export/realm` | yes | D1 | `/api/v1` and `/json` |
| `POST /export/realm` | yes | D1 | `/api/v1` and `/json` |
| `GET /export/realm/consents` | yes | D1 | `/api/v1` and `/json` |
| `GET /invites` | yes | U1 | `/api/v1` and `/json` |
| `POST /invites` | yes | U1 | `/api/v1` and `/json` |
| `POST /invites/multiuse` | yes | U1 | `/api/v1` and `/json` |
| `DELETE /invites/{invite_id}` | yes | U1 | `/api/v1` and `/json` |
| `DELETE /invites/multiuse/{invite_id}` | yes | U1 | `/api/v1` and `/json` |
| `POST /invites/{invite_id}/resend` | yes | U1 | `/api/v1` and `/json` |
| `POST /register` | yes | M4, W1 | `/api/v1` and `/json` |
| `GET /server_settings` | yes | F4 | `/api/v1` without signing in |
| `PATCH /settings` | yes | U3, W4 | `/api/v1` and `/json` |
| `GET /streams/{stream_id}/members` | yes | M1 | `/api/v1` and `/json` |
| `GET /streams` | yes | M1 | `/api/v1` and `/json` |
| `GET /streams/{stream_id}` | yes | M1 | `/api/v1` and `/json` |
| `DELETE /streams/{stream_id}` | yes | M1 | `/api/v1` and `/json` |
| `PATCH /streams/{stream_id}` | yes | M1 | `/api/v1` and `/json` |
| `POST /streams/{stream_id}/delete_topic` | yes | M6 | `/api/v1` and `/json` |
| `POST /typing` | yes | M4 | `/api/v1` and `/json` |
| `POST /messages/{message_id}/typing` | yes | M4 | `/api/v1` and `/json` |
| `POST /channels/create` | yes | M1 | `/api/v1` and `/json` |
| `POST /user_groups/create` | yes | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/members` | yes | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/members` | yes | U1 | `/api/v1` and `/json` |
| `PATCH /user_groups/{user_group_id}` | yes | U1 | `/api/v1` and `/json` |
| `GET /user_groups` | yes | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/subgroups` | yes | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/subgroups` | yes | U1 | `/api/v1` and `/json` |
| `GET /user_groups/{user_group_id}/members/{user_id}` | yes | U1 | `/api/v1` and `/json` |
| `POST /user_groups/{user_group_id}/deactivate` | yes | U1 | `/api/v1` and `/json` |
| `POST /channel_folders/create` | yes | M1 | `/api/v1` and `/json` |
| `GET /channel_folders` | yes | M1 | `/api/v1` and `/json` |
| `PATCH /channel_folders` | yes | M1 | `/api/v1` and `/json` |
| `PATCH /channel_folders/{channel_folder_id}` | yes | M1 | `/api/v1` and `/json` |
| `GET /bots` | yes | B1 | `/api/v1` and `/json` |
| `POST /bots` | yes | B1 | `/api/v1` and `/json` |
| `PATCH /bots/{bot_id}` | yes | B1 | `/api/v1` and `/json` |
| `DELETE /bots/{bot_id}` | yes | B1 | `/api/v1` and `/json` |
| `GET /bots/{bot_id}/api_key` | yes | B1 | `/api/v1` and `/json` |
| `POST /bots/{bot_id}/api_key/regenerate` | yes | B1 | `/api/v1` and `/json` |

## Left out

| Operation | Why |
|---|---|
| `POST /jwt/fetch_api_key` | JWT sign-in isn't planned |
| `POST /dev_fetch_api_key` | for development only, never on a real server |
| `GET /dev_list_users` | for development only, never on a real server |
| `GET /bot_storage` | for Zulip's own bots that run on the server |
| `PUT /bot_storage` | for Zulip's own bots that run on the server |
| `DELETE /bot_storage` | for Zulip's own bots that run on the server |
| `GET /navigation_views` | W3 leaves out custom layouts |
| `POST /navigation_views` | W3 leaves out custom layouts |
| `PATCH /navigation_views/{fragment}` | W3 leaves out custom layouts |
| `DELETE /navigation_views/{fragment}` | W3 leaves out custom layouts |
| `GET /saved_snippets` | M10, after 0.1.0 |
| `POST /saved_snippets` | M10, after 0.1.0 |
| `PATCH /saved_snippets/{saved_snippet_id}` | M10, after 0.1.0 |
| `DELETE /saved_snippets/{saved_snippet_id}` | M10, after 0.1.0 |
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
