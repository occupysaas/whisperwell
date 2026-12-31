import type { useLiveStore } from '../live/live'
import { allows, type Value } from '../people/groups'
import type { Message } from './message'

type Live = ReturnType<typeof useLiveStore>
const within = (m: Message, limit: unknown, now: number) => typeof limit !== 'number' || now / 1000 - m.timestamp < limit

/** Whether to offer it. The server checks it again. */
export const mayEdit = (live: Live, m: Message, now: number) => m.sender_id === live.me && !m.submessages?.length && live.realm.allow_message_editing === true
  && !live.channels.get(m.stream_id ?? 0)?.archived && within(m, live.realm.message_content_edit_limit_seconds, now)

export function mayDelete(live: Live, m: Message, now: number) {
  const channel = live.channels.get(m.stream_id ?? 0)
  if (channel?.archived || !live.groups.length) return false
  // A guest never has the organization's permission, whatever group they are in.
  const any = [live.role === 600 ? undefined : live.realm.can_delete_any_message_group as Value | undefined, channel?.deleteAny]
  const own = [live.realm.can_delete_own_message_group as Value | undefined, channel?.deleteOwn]
  const one = (values: (Value | undefined)[]) => values.some((v) => v !== undefined && allows(live.groups, v, live.me))
  return one(any) || ((m.sender_id === live.me || live.ownBots.has(m.sender_id)) && one(own) && within(m, live.realm.message_content_delete_limit_seconds, now))
}

export function moveRights(live: Live, m: Message, now: number, destination = m.stream_id) {
  const from = live.channels.get(m.stream_id ?? 0)
  const to = live.channels.get(destination ?? 0)
  const active = !!from && !from.archived
  const role = live.role ?? 600
  const has = (value: unknown) => value != null && allows(live.groups, value as Value, live.me)
  const runs = (value: unknown) => role <= 200 || (role !== 600 && has(value))
  const timely = (limit: unknown) => role <= 300 || within(m, limit, now)
  const out = active && timely(live.realm.move_messages_between_streams_limit_seconds)
    && (runs(from.administer) || has(from.moveOut) || (role !== 600 && has(live.realm.can_move_messages_between_channels_group)))
  const rename = active && timely(live.realm.move_messages_within_stream_limit_seconds)
    && (runs(from.administer) || runs(to?.administer) || has(from.moveWithin) || has(to?.moveWithin) || has(live.realm.can_move_messages_between_topics_group))
  const resolve = active && !!m.subject && (has(from.resolve) || has(live.realm.can_resolve_topics_group))
  return { out, rename, resolve, move: out || rename }
}
