import { zulip } from '../api/zulip'
import { allows, type Group, type Value } from '../people/groups'
import { roles } from '../people/roles'

export interface Stream {
  stream_id: number
  name: string
  description: string
  subscriber_count: number
  invite_only: boolean
  history_public_to_subscribers: boolean
  is_default: boolean
  is_archived: boolean
  message_retention_days: number | null
  can_administer_channel_group: Value
  can_add_subscribers_group: Value
  can_remove_subscribers_group: Value
  can_subscribe_group: Value
  can_send_message_group: Value
  can_delete_any_message_group: Value
  can_delete_own_message_group: Value
  can_move_messages_out_of_channel_group: Value
  can_move_messages_within_channel_group: Value
  can_resolve_topics_group: Value
}

export function rights(groups: Group[], me: number, role: number | undefined, realm: Record<string, unknown>) {
  const member = !!role && role !== roles.guest
  const has = (value: unknown) => member && value != null && allows(groups, value as Value, me)
  const add = has(realm.can_add_subscribers_group)
  return {
    public: has(realm.can_create_public_channel_group),
    private: has(realm.can_create_private_channel_group),
    forChannel(c: Stream, joined: boolean) {
      const manage = member && (role! <= roles.administrator || has(c.can_administer_channel_group))
      const invite = has(c.can_add_subscribers_group)
      const read = joined || (member && (!c.invite_only || invite || has(c.can_subscribe_group)))
      return { manage, read, join: member && read, add: member && read && (manage || add || invite), remove: manage || has(c.can_remove_subscribers_group) }
    },
  }
}

export function unchanged(a: Stream, b: Stream) {
  return !b.is_archived && a.name === b.name && a.description === b.description &&
    a.invite_only === b.invite_only && a.history_public_to_subscribers === b.history_public_to_subscribers
}

export async function check(c: Stream, conflict: string) {
  const { stream } = await zulip('get', '/streams/{stream_id}', { path: { stream_id: c.stream_id } })
  if (!unchanged(c, stream as unknown as Stream)) throw new Error(conflict)
}

export function accepted(ids: number[], name: string, answer: { subscribed?: unknown; already_subscribed?: unknown }) {
  return ids.every(id => [answer.subscribed, answer.already_subscribed].some(list =>
    (list as Record<number, string[]> | undefined)?.[id]?.includes(name)))
}
