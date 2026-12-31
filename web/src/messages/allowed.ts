import type { useLiveStore } from '../live/live'
import { allows, type Value } from '../people/groups'
import type { Message } from './message'

type Live = ReturnType<typeof useLiveStore>
const within = (m: Message, limit: unknown, now: number) => typeof limit !== 'number' || now / 1000 - m.timestamp < limit

/** Whether to offer it. The server checks it again. */
export const mayEdit = (live: Live, m: Message, now: number) => m.sender_id === live.me && live.realm.allow_message_editing === true
  && !live.channels.get(m.stream_id ?? 0)?.archived && within(m, live.realm.message_content_edit_limit_seconds, now)

export function mayDelete(live: Live, m: Message, now: number) {
  const channel = live.channels.get(m.stream_id ?? 0)
  if (channel?.archived || !live.groups.length) return false
  const any = [live.realm.can_delete_any_message_group as Value | undefined, channel?.deleteAny]
  const own = [live.realm.can_delete_own_message_group as Value | undefined, channel?.deleteOwn]
  const one = (values: (Value | undefined)[]) => values.some((v) => v !== undefined && allows(live.groups, v, live.me))
  return one(any) || ((m.sender_id === live.me || live.ownBots.has(m.sender_id)) && one(own) && within(m, live.realm.message_content_delete_limit_seconds, now))
}
