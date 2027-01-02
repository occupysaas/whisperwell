# Compared with a real Zulip

Written by `go generate ./test/parity`. Don't edit it.

The same requests go to Whisperwell and to the Zulip version in
[upstream.md](../upstream.md), and the answers have to be the same. CI checks both. A case
says what it shows and which of Zulip's own tests it was made from. There is no
percentage: many of those tests check several things at once, or only Zulip's
inside.

- **Same:** every answer is like Zulip's, apart from the differences below that are everywhere.
- **Differs on purpose:** [decisions.md](decisions.md) gives the reasons.
- **Not yet:** it needs an operation that isn't built. Whatever comes before that is compared.

Everywhere:

- `headers.WWW-Authenticate`: Zulip has `"Basic realm=\"zulip\""`, we have `"Basic realm=\"whisperwell\""`. Zulip's name isn't our brand.
- `headers.WWW-Authenticate`: Zulip has `"Session realm=\"zulip\""`, we have `"Session realm=\"whisperwell\""`. Zulip's name isn't our brand.
- `body`: Zulip has `"a page"`, we have `{"code":"BAD_REQUEST","msg":"There is nothing at this address.","result":"error"}`. A program can always read the answer.
- `headers.Content-Type`: Zulip has `"not JSON, although the body is"`, we have `"(missing)"`. JSON is sent as JSON.
- `body.max_message_id`: Zulip has `"a message"`, we have `"no message"`. Zulip writes to new people. M2 brings messages.

## Access

| Case | State | From |
|---|---|---|
| Which sign-in methods a phone sees | same | `test_auth_backends.py: FetchAuthBackends` |
| Which sign-in methods a phone sees with passwords off | same | `test_auth_backends.py: FetchAuthBackends` |
| Sign in with a password and use the key | same | `test_auth_backends.py: FetchAPIKeyTest` |
| A program tries to sign in where passwords are off | same | `test_auth_backends.py: FetchAPIKeyTest` |
| What happens to a program's key when an administrator deactivates the account | differs on purpose in 1 place | `test_users.py: ActivateTest`, `test_auth_backends.py: FetchAPIKeyTest` |
| A program tries the right and wrong passwords after the account ends | differs on purpose in 2 places | `test_users.py: ActivateTest`, `test_auth_backends.py: FetchAPIKeyTest` |
| Only the replacement works | same | `test_auth_backends.py: FetchAPIKeyTest`, `test_decorators.py: TestValidateApiKey` |
| What the server says about itself, with and without a key | differs on purpose in 4 places | `test_auth_backends.py: FetchAuthBackends` |
| Requests without a key, and with one that doesn't work | differs on purpose in 1 place | `test_decorators.py: TestValidateApiKey`, `test_decorators.py: RestAPITest` |
| A session doesn't work for programs, and a key doesn't work for pages | same | `test_decorators.py: RestAPITest` |
| Addresses and methods that don't exist | same | `test_decorators.py: RestAPITest` |
| Values that are missing or have the wrong type | same | `test_message_send.py: MessagePOSTTest` |

Not asked:

- Rate limits. The real Zulip in the tests has none.
- Incoming webhooks of tools other than GitHub and those that use Slack's format.

## Events

| Case | State | From |
|---|---|---|
| A direct message arrives at the two people it's between, and at nobody else, the owner included | same | `test_event_queue.py: EventQueueTest` |

Not asked:

- Everything but one direct message. M4 adds the rest. This case shows that the tool can save events.

## People

| Case | State | From |
|---|---|---|
| Everyone, as an owner, a member and a guest, and only some people | same | `test_users.py: GetProfileTest`, `test_users.py: BulkUsersTest` |
| Someone by their number and their address, someone deactivated and nobody | same | `test_users.py: GetProfileTest`, `test_users.py: PermissionTest.test_access_user_by_id` |
| What someone sees about themselves | same | `test_users.py: GetProfileTest.test_get_user_profile` |
| An owner gives and takes every role, but someone has to stay an owner | same | `test_users.py: PermissionTest.test_owner_api`, `test_users.py: PermissionTest.check_user_role_change` |
| Administrators change every role but the owner's, and others none | same | `test_users.py: PermissionTest.test_admin_api`, `test_users.py: PermissionTest.test_user_cannot_promote_to_admin` |
| Names that are allowed and not, and who may change them | same | `test_users.py: PermissionTest.test_admin_user_can_change_full_name`, `test_users.py: PermissionTest.test_admin_cannot_set_full_name_with_invalid_characters`, `test_users.py: PermissionTest.test_not_allowed_format` |
| Changing someone who is named by their address | same | `test_users.py: UpdateUserByEmailEndpointTest` |
| Changing an email address needs a permission that only the server gives. Ines has it | differs on purpose in 4 places | `test_users.py: AdminChangeUserEmailTest` |
| Creating an account needs a permission that only the server gives. Ines has it | differs on purpose in 2 places | `test_users.py: AdminCreateUserTest` |
| Who may deactivate whom, and what is left of them | same | `test_users.py: ActivateTest` |
| Anyone can end their own account, except the last owner | same | `test_users.py: ActivateTest`, `test_users.py: DeactivateActionsTest` |

## Groups

| Case | State | From |
|---|---|---|
| The groups that follow from the roles, and who is in them | same | `test_user_groups.py: UserGroupAPITestCase.test_user_group_get`, `test_user_groups.py: UserGroupAPITestCase.test_editing_system_user_groups`, `test_user_groups.py: UserGroupAPITestCase.test_get_user_group_members` |
| Who may make a group, and what its name, people and settings can be | same | `test_user_groups.py: UserGroupAPITestCase.test_user_group_create`, `test_user_groups.py: UserGroupAPITestCase.test_creating_groups_with_subgroups`, `test_user_groups.py: UserGroupAPITestCase.test_set_group_settings_during_user_group_creation` |
| Name, description and settings, by someone who manages the group and others | same | `test_user_groups.py: UserGroupAPITestCase.test_user_group_update`, `test_user_groups.py: UserGroupAPITestCase.test_update_user_group_permission_settings`, `test_user_groups.py: UserGroupAPITestCase.test_update_can_mention_group_setting_with_previous_value_passed`, `test_user_groups.py: UserGroupAPITestCase.test_user_group_update_to_already_existing_name` |
| Adding, removing, joining and leaving, by each setting | same | `test_user_groups.py: UserGroupAPITestCase.test_update_members_of_user_group`, `test_user_groups.py: UserGroupAPITestCase.test_adding_yourself_to_group`, `test_user_groups.py: UserGroupAPITestCase.test_leaving_a_group` |
| Putting groups inside others, never in a circle, and who is then in which | same | `test_user_groups.py: UserGroupAPITestCase.test_updating_subgroups_of_user_group`, `test_user_groups.py: UserGroupAPITestCase.test_get_is_user_group_member_status`, `test_user_groups.py: UserGroupAPITestCase.test_get_subgroups_of_user_group`, `test_user_groups.py: UserGroupAPITestCase.test_guest_users_cannot_access_user_group_endpoints` |
| A group that something uses stays. Others can be deactivated and come back | same | `test_user_groups.py: UserGroupAPITestCase.test_user_group_deactivation`, `test_user_groups.py: UserGroupAPITestCase.test_user_group_deactivation_with_group_used_for_settings`, `test_user_groups.py: UserGroupAPITestCase.test_user_group_reactivation` |

## Invitations

| Case | State | From |
|---|---|---|
| Each role invites people as each role | same | `test_invite.py: InviteUserTest.test_successful_invite_user_as_owner_from_owner_account`, `test_invite.py: InviteUserTest.test_invite_user_as_owner_from_admin_account`, `test_invite.py: InviteUserTest.test_successful_invite_user_as_admin_from_admin_account`, `test_invite.py: InviteUserTest.test_invite_user_as_moderator_from_moderator_account`, `test_invite.py: InviteUserTest.test_successful_invite_user_as_guest_from_normal_account`, `test_invite.py: InviteUserTest.test_guest_user_invitation` |
| Several addresses, wrong ones, and those with an account | differs on purpose in 1 place | `test_invite.py: InviteUserTest.test_multi_user_invite`, `test_invite.py: InviteUserTest.test_missing_or_invalid_params`, `test_invite.py: InviteUserTest.test_invite_existing_user`, `test_invite.py: InviteUserTest.test_invite_some_existing_some_new`, `test_invite.py: InviteUserTest.test_invite_from_now_deactivated_user`, `test_invite.py: InviteUserTest.test_successful_invite_user_with_name_and_normal_one`, `test_invite.py: InviteeEmailsParserTests` |
| How long an invitation works, its groups, and values that are wrong | same | `test_invite.py: InviteUserTest.test_invite_user_as_invalid_type`, `test_invite.py: InviteUserTest.test_invalid_stream`, `test_invite.py: InviteUserTest.test_invalid_user_group`, `test_invite.py: InviteUserTest.test_invite_user_with_specified_user_groups_when_cannot_add_members`, `test_invite.py: InvitationsTestCase.test_get_never_expiring_invitations` |
| Who revokes an invitation or sends it again: the inviter and administrators | same | `test_invite.py: InvitationsTestCase.test_successful_delete_invitation`, `test_invite.py: InvitationsTestCase.test_successful_member_delete_invitation`, `test_invite.py: InvitationsTestCase.test_successful_resend_invitation`, `test_invite.py: InvitationsTestCase.test_successful_member_resend_invitation`, `test_invite.py: InvitationsTestCase.test_successful_get_open_invitations` |
| Invitations for owners, as an administrator | differs on purpose in 1 place | `test_invite.py: InvitationsTestCase.test_delete_owner_invitation`, `test_invite.py: InvitationsTestCase.test_resend_owner_invitation` |
| Sending an invitation again at once | differs on purpose in 8 places | `test_invite.py: InvitationsTestCase.test_resend_never_expiring_invitation` |
| Links for several people: who makes, sees and revokes them | differs on purpose in 5 places | `test_invite.py: MultiuseInviteTest.test_create_multiuse_link_api_call`, `test_invite.py: MultiuseInviteTest.test_multiuse_link_for_inviting_as_moderator`, `test_invite.py: MultiuseInviteTest.test_multiuse_link_for_inviting_as_owner`, `test_invite.py: MultiuseInviteTest.test_create_multiuse_link_invalid_stream_api_call`, `test_invite.py: MultiuseInviteTest.test_create_multiuse_link_invalid_user_group_api_call`, `test_invite.py: InvitationsTestCase.test_delete_multiuse_invite` |

Not asked:

- Accepting one. Zulip has pages for that and no operations, and ours is our own.

## Channels

| Case | State | From |
|---|---|---|
| Leaving, rejoining and adding a person who is already in the channel | same | `test_subs.py: SubscriptionAPITest` |
| What a member sees when a channel becomes private and they are removed | same | `test_subs.py: SubscriptionAPITest` |
| New channels with every kind of value, and what they look like | same | `test_channel_creation.py: TestCreateStreams.test_create_stream_using_add_channel`, `test_subs.py: SubscriptionAPITest` |
| Channels that can't be made, and by whom | same | `test_channel_creation.py: TestCreateStreams`, `test_subs.py: SubscriptionAPITest.test_user_settings_for_creating_public_streams` |
| Public and private channels, as each kind of person | same | `test_channel_access.py: AccessStreamTest`, `test_channel_fetch.py: GetStreamsTest`, `test_channel_fetch.py: GetSubscribersTest` |
| Joining, making a channel by joining it, colors, leaving and coming back | differs on purpose in 1 place | `test_subs.py: SubscriptionAPITest`, `test_subscription_settings.py: SubscriptionPropertiesTest` |
| Who may put people in a channel and take them out | differs on purpose in 9 places | `test_channel_permissions.py: ChannelSubscriptionPermissionTest`, `test_subs.py: StreamAdminTest.test_remove_already_not_subbed`, `test_channel_permissions.py: ChannelSubscriptionPermissionTest.test_can_remove_subscribers_group` |
| Changing each part of a channel, and values that are wrong | same | `test_subs.py: StreamAdminTest`, `test_channel_permissions.py: ChannelSubscriptionPermissionTest` |
| Who may change and archive public and private channels | same | `test_subs.py: StreamAdminTest`, `test_channel_access.py: AccessStreamTest` |
| Choosing the channels that new accounts start in | same | `test_default_channels.py: DefaultStreamTest`, `test_subs.py: StreamAdminTest.test_deactivate_stream_removes_default_stream` |
| Someone's own color, muting and notifications of a channel | same | `test_subscription_settings.py: SubscriptionPropertiesTest`, `test_subs.py: SubscriptionRestApiTest.test_api_invalid_property` |
| Making, changing, sorting and archiving folders | same | `test_channel_folders.py: ChannelFolderCreationTest`, `test_channel_folders.py: GetChannelFoldersTest`, `test_channel_folders.py: UpdateChannelFoldersTest`, `test_channel_folders.py: ReorderChannelFolderTest` |
| Inviting people to channels | same | `test_invite.py: InviteUserTest.test_invalid_stream`, `test_invite.py: InviteUserTest.test_invite_without_permission_to_subscribe_others` |

## Messages

| Case | State | From |
|---|---|---|
| What people are told by message when someone puts them in a channel or takes them out | differs on purpose in 8 places | `test_subs.py: StreamAdminTest.test_notification_multiple_channels_unsubscription`, `test_subs.py: StreamAdminTest.test_no_notification_when_send_messages_disabled`, `test_subs.py: SubscriptionAPITest.test_successful_subscriptions_notifies_pm` |
| A message to a channel, to one person, to several and to oneself, and what it looks like | same | `test_message_send.py: MessagePOSTTest.test_long_topic`, `test_message_send.py: PersonalMessageSendTest.test_group_direct_message`, `test_message_dict.py: TestMessageForIdsDisplayRecipientFetching`, `test_message_topics.py: EmptyTopicNameTest` |
| Messages that can't be sent | differs on purpose in 4 places | `test_message_send.py: MessagePOSTTest`, `test_message_send.py: ExtractTest`, `test_message_send.py: SendToStrTest` |
| Each kind of person, to each kind of channel | differs on purpose in 9 places | `test_message_send.py: MessagePOSTTest.test_can_send_message_group_permission`, `test_message_send.py: MessagePOSTTest.test_can_create_topic_group_permission`, `test_message_send.py: CheckMessageTest.test_guest_user_can_send_message`, `test_message_send.py: CheckMessageTest.test_message_send_in_channel_with_topics_disabled` |
| Words in topics and messages, links, mentions and matching by number | differs on purpose in 6 places | `test_message_fetch.py: GetOldMessagesTest` |
| Parts of a list before, after and around a message, by number and by date | same | `test_message_fetch.py: GetOldMessagesTest`, `test_message_fetch.py: PostProcessTest` |
| Filters for places and people, alone, together and turned around | same | `test_message_fetch.py: NarrowBuilderTest`, `test_message_fetch.py: IncludeHistoryTest.test_ok_to_include_history`, `test_message_fetch.py: GetOldMessagesTest` |
| Messages from before someone came, while they were there, away and back, in each kind of channel | differs on purpose in 15 places | `test_message_fetch.py: IncludeHistoryTest.test_ok_to_include_history`, `test_message_topics.py: TopicHistoryTest.test_topics_history`, `test_message_fetch.py: GetOldMessagesTest.test_message_fetch_for_inaccessible_message_ids` |

## Bots

| Case | State | From |
|---|---|---|
| Making bots, what is refused, changing them, and who hears about it | differs on purpose in 15 places | `test_bots.py: BotTest.test_add_bot`, `test_bots.py: BotTest.test_patch_bot_full_name`, `test_bots.py: BotTest.test_patch_bot_to_stream` |
| A bot that answers from another server: what it needs, its address, and who hears about it | differs on purpose in 20 places | `test_bots.py: BotTest.test_create_outgoing_webhook_bot`, `test_bots.py: BotTest.test_patch_outgoing_webhook_bot`, `test_bots.py: BotTest.test_outgoing_webhook_invalid_interface` |
| A bot gets another owner and another key, and is turned off and on | differs on purpose in 5 places | `test_bots.py: BotTest.test_patch_bot_owner`, `test_bots.py: BotTest.test_deactivate_bot`, `test_users.py: ActivateTest` |
| The key of a bot for incoming webhooks only sends messages, also without naming a channel | differs on purpose in 2 places | `test_decorators.py: TestValidateApiKey.test_validate_api_key_if_profile_is_incoming_webhook_and_is_webhook_endpoint`, `test_message_send.py: MessagePOSTTest` |

## Events

| Case | State | From |
|---|---|---|
| Who hears of a new channel, and of people who come and go | differs on purpose in 6 places | `test_events.py: SubscribeActionTest` |
| For how many days messages are kept: who changes it, and what programs hear | same | `test_retention.py`, `test_subs.py: StreamAdminTest`, `test_realm.py: RealmTest` |
| What programs hear when a channel changes | same | `test_events.py: SubscribeActionTest`, `test_events.py: NormalActionsTest` |
| Archived channels, for programs that know them and for older ones | same | `test_events.py: SubscribeActionTest` |
| Becoming a guest, and a member again | same | `test_events.py: NormalActionsTest` |
| What everyone hears about folders | same | `test_events.py: ChannelFolderActionTest` |
| What a program gets about channels when it registers | same | `test_event_system.py: FetchInitialStateDataTest`, `test_channel_fetch.py: GetSubscribersTest` |

Not asked:

- Everything but one direct message. M4 adds the rest. This case shows that the tool can save events.

## Drafts

| Case | State | From |
|---|---|---|
| Saving drafts, changing and deleting them, with the events | differs on purpose in 1 place | `test_drafts.py: DraftCreationTests, DraftEditTests, DraftDeleteTests, DraftFetchTest` |
| What is refused, and what turning drafts off does | same | `test_drafts.py: DraftCreationTests, DraftEditTests, DraftDeleteTests` |

## Events

| Case | State | From |
|---|---|---|
| What a program may ask for when it registers, and what is refused | differs on purpose in 2 places | `test_event_system.py: EventsEndpointTest`, `test_event_system.py: GetEventsTest` |
| What a program confirms with its next request, and whose queue it is | same | `test_event_queue.py: EventQueueTest`, `test_event_system.py: GetEventsTest` |
| Who gets a message to a channel, and with which filters | same | `test_event_queue.py: EventQueueTest` |

Not asked:

- Everything but one direct message. M4 adds the rest. This case shows that the tool can save events.

## Exports

| Case | State | From |
|---|---|---|
| Who may export, and who agreed that their private messages are exported | same | `test_realm_export.py: RealmExportTest` |

## People

| Case | State | From |
|---|---|---|
| Setting up profile fields: every kind, what is refused, their order, and who hears it | same | `test_custom_profile_data.py: CreateCustomProfileFieldTest`, `test_custom_profile_data.py: UpdateCustomProfileFieldTest`, `test_custom_profile_data.py: ReorderCustomProfileFieldTest` |
| What people say in the fields of their profile, by themselves and through an administrator, and who hears it | same | `test_custom_profile_data.py: UpdateCustomProfileFieldTest`, `test_custom_profile_data.py: DeleteCustomProfileFieldTest`, `test_custom_profile_data.py: ListCustomProfileFieldTest` |

## Files

| Case | State | From |
|---|---|---|
| Uploading a file, who can open it, and deleting it | differs on purpose in 3 places | `test_upload.py: FileUploadTest`, `test_attachments.py: AttachmentsTests` |
| The owner hears when a file is uploaded and deleted | same | `test_attachments.py: AttachmentsTests` |

Not asked:

- Previews, and pictures that are hostile. The third part of M8 adds them. Until then a preview address is the same 404 as a missing file.
- Headers, ranges and how much may be stored. The saved answers keep only a few headers, so Go tests check those.

## Flags

| Case | State | From |
|---|---|---|
| What counts as unread, and each way to mark it as read or unread | same | `test_message_flags.py: UnreadCountTests`, `test_message_flags.py: MarkAllAsReadEndpointTest`, `test_message_flags.py: FixUnreadTests`, `test_message_flags.py: GetUnreadMsgsTest` |
| Other flags, those that nobody can set, and messages that someone may not read | differs on purpose in 1 place | `test_message_flags.py: MessageAccessTests`, `test_message_flags.py: MarkUnreadTest`, `test_message_flags.py: PersonalMessagesFlagTest` |
| Filters for unread messages and stars, and lists that begin at the first unread message | same | `test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_some_unread_messages`, `test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_no_unread_messages` |
| Messages from before someone joined, and who has read a message | same | `test_message_flags.py: MarkUnreadTest`, `test_read_receipts.py: TestReadReceipts` |
| What the other programs of a person hear | differs on purpose in 2 places | `test_events.py: NormalActionsTest` |

## Messages

| Case | State | From |
|---|---|---|
| Linkifier order, state, events, saved bodies and current topic links | differs on purpose in 1 place | `test_realm_linkifiers.py: linkifiers` |
| Formatting before sending, including silent mentions and code | same | `test_message_send.py: render_message_backend` |
| Mentions in history, events and flag operations, including direct wildcards | same | `test_message_send.py: wildcard mentions`, `test_message_flags.py: mentions` |
| Edit with the same topic, stale content and history for another reader | differs on purpose in 1 place | `test_message_edit.py` |
| Delete a direct message with both versions of the event | same | `test_message_delete.py` |
| Delete all messages in a topic, as an administrator and as others | differs on purpose in 2 places | `test_message_topics.py` |
| Move messages and inspect history with change_one | same | `test_message_move_topic.py`, `test_message_move_stream.py` |
| Move messages and inspect history with change_later | same | `test_message_move_topic.py`, `test_message_move_stream.py` |
| Move messages and inspect history with change_all | same | `test_message_move_topic.py`, `test_message_move_stream.py` |
| Move messages and inspect history with resolve | same | `test_message_move_topic.py`, `test_message_move_stream.py` |

## Events

| Case | State | From |
|---|---|---|
| Other names and roles, and accounts that end and come back | differs on purpose in 2 places | `test_events.py: NormalActionsTest`, `test_events.py: UserDisplayActionTest` |
| Groups that begin, change and end, for programs that know groups that are turned off and for others | same | `test_events.py: NormalActionsTest` |
| Who hears that there are other invitations | same | `test_events.py: NormalActionsTest` |
| What a program gets about people, groups, permissions and limits when it registers | same | `test_event_system.py: FetchInitialStateDataTest` |

Not asked:

- Everything but one direct message. M4 adds the rest. This case shows that the tool can save events.

## Polls

| Case | State | From |
|---|---|---|
| Making a poll, voting, adding an option and changing the question | same | `test_widgets.py: WidgetContentTestCase`, `test_submessage.py: TestBasics` |

## Presence

| Case | State | From |
|---|---|---|
| Reports, history, one person and the whole organization | same | `test_presence.py: UserPresenceTests`, `test_presence.py: SingleUserPresenceTests`, `test_presence.py: GetRealmStatusesTest` |
| Coming online in both event formats | same | `test_presence.py: UserPresenceTests` |

## Reactions

| Case | State | From |
|---|---|---|
| Two names for one reaction, duplicate votes and removal | same | `test_reactions.py: DefaultEmojiReactionTests` |
| Upload, list and turn off an emoji | same | `test_realm_emoji.py: RealmEmojiTest` |

## Scheduled

| Case | State | From |
|---|---|---|
| Planning a message, changing it and deleting it, with the events | same | `test_scheduled_messages.py: ScheduledMessageTest` |
| What is refused | differs on purpose in 3 places | `test_scheduled_messages.py: ScheduledMessageTest` |
| Reminders of messages, with the events and what is refused | differs on purpose in 8 places | `test_reminders.py: RemindersTest` |

## Settings

| Case | State | From |
|---|---|---|
| Settings, defaults, and changes for another person | differs on purpose in 2 places | `test_settings.py: ChangeSettingsTest`, `test_realm.py: RealmAPITest` |
| Only the person muting hears about it | same | `test_muted_users.py: MutedUsersTests` |

## People

| Case | State | From |
|---|---|---|
| Saying what one is doing, for oneself and as an administrator, and who hears it | same | `test_user_status.py: UserStatusTest` |
| Choosing and removing a picture of oneself, and who hears it | same | `test_upload.py: AvatarTest` |

## Topics

| Case | State | From |
|---|---|---|
| Topics that someone mutes, unmutes or follows, and what isn't possible | same | `test_user_topics.py: MutedTopicsTests`, `test_user_topics.py: UnmutedTopicsTests`, `test_user_topics.py: UserTopicsTests.test_invalid_visibility_policy`, `test_user_topics.py: MutedTopicsTestsDeprecated` |
| Topics that someone follows or unmutes because they write there | same | `test_user_topics.py: AutomaticallyFollowTopicsTests`, `test_user_topics.py: AutomaticallyUnmuteTopicsTests` |
| Filters for topics that are followed or muted, the first unread message, and counts | same | `test_message_fetch.py: NarrowBuilderTest.test_add_term_using_is_operator_for_followed_topics`, `test_message_fetch.py: GetOldMessagesTest.test_use_first_unread_anchor_with_muted_topics`, `test_message_fetch.py: GetOldMessagesTest.test_exclude_muting_conditions` |
| What programs hear about topics, and recent conversations | differs on purpose in 1 place | `test_events.py: NormalActionsTest.test_muted_topics_events` |

## Typing

| Case | State | From |
|---|---|---|
| Starting and stopping to write in a channel and a direct message, and who hears it | same | `test_typing.py: TypingHappyPathTestDirectMessages`, `test_typing.py: TypingHappyPathTestStreams`, `test_typing.py: TestSendTypingNotificationsSettings` |
| What is refused | same | `test_typing.py: TypingValidateOperatorTest`, `test_typing.py: TypingValidateToArgumentsTest`, `test_typing.py: TypingValidateStreamIdTopicArgumentsTest` |
| Starting and stopping to change a message | same | `test_typing.py: TypingMessageEditTest` |

## Webhooks

| Case | State | From |
|---|---|---|
| Messages in the format of Slack's incoming webhooks, as many tools send them | differs on purpose in 1 place | `slack_incoming/tests.py: SlackIncomingHookTests` |
| Events of GitHub, and which of them an address asks for | same | `github/tests.py: GitHubWebhookTest` |
| Events of Jira: issues, changes and comments | same | `jira/tests.py: JiraHookTests` |
| What a tool hears when its address or its request is wrong | differs on purpose in 8 places | `test_webhooks_common.py: WebhooksCommonTestCase`, `test_decorators.py: DecoratorTestCase.test_webhook_http_401` |
