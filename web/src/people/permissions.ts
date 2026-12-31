import { api, type Schemas } from '../api/client'
import { allows, type Group } from './groups'

export type Permission = Schemas['Permission']

/** What each permission of the server allows, as a message key. */
export const permissionLabels: Record<string, string> = {
  can_create_public_channel_group: 'permissions.createPublic',
  can_create_private_channel_group: 'permissions.createPrivate',
  can_add_subscribers_group: 'permissions.addToChannels',
  can_add_custom_emoji_group: 'permissions.addEmoji',
  can_create_bots_group: 'permissions.createBots',
  can_create_write_only_bots_group: 'permissions.createWebhooks',
  can_set_topics_policy_group: 'permissions.setTopics',
  can_set_delete_message_policy_group: 'permissions.setDeleting',
  direct_message_initiator_group: 'permissions.startDirect',
  direct_message_permission_group: 'permissions.allowDirect',
  can_invite_users_group: 'permissions.invite',
  create_multiuse_invite_group: 'permissions.inviteSeveral',
  can_create_groups: 'permissions.createGroups',
  can_manage_all_groups: 'permissions.manageGroups',
  can_mention_many_users_group: 'permissions.mentionMany',
  can_move_messages_between_topics_group: 'permissions.moveTopics',
  can_move_messages_between_channels_group: 'permissions.moveChannels',
  can_resolve_topics_group: 'permissions.resolve',
  can_delete_any_message_group: 'permissions.deleteAny',
  can_delete_own_message_group: 'permissions.deleteOwn',
}
/** Administrators have these whatever the value says. */
export const always = ['can_move_messages_between_topics_group', 'can_move_messages_between_channels_group', 'can_set_topics_policy_group', 'can_set_delete_message_policy_group']

export async function loadPermissions() {
  const { data } = await api.GET('/whisperwell/1/permissions')
  if (!data) throw new Error()
  return data.permissions
}

/** The permissions that someone who isn't a guest has. */
export const held = (all: readonly Permission[], groups: readonly Group[], user?: number) =>
  user === undefined ? [] : all.filter((p) => allows(groups, p.value, user)).map((p) => p.name)
