import { expect, it } from 'vitest'
import type { useLiveStore } from '../live/live'
import { mayDelete, mayEdit } from './allowed'
import type { Message } from './message'

const group = (id: number, members: number[]) => ({ id, members, direct_subgroup_ids: [], deactivated: false })
const live = (more = {}) => ({
  me: 1, groups: [group(10, [1, 2]), group(11, [3]), group(12, [])], ownBots: new Set([9]), channels: new Map([[5, { archived: false }], [6, { archived: true }]]),
  realm: { allow_message_editing: true, message_content_edit_limit_seconds: 600, message_content_delete_limit_seconds: 600, can_delete_any_message_group: 11, can_delete_own_message_group: 10 }, ...more,
}) as unknown as ReturnType<typeof useLiveStore>
const from = (sender_id: number, stream_id = 5) => ({ sender_id, stream_id, timestamp: 1000 }) as Message
const soon = 1_100_000
const late = 1_700_000

it('offers what the server allows', () => {
  expect([mayEdit(live(), from(1), soon), mayEdit(live(), from(1), late), mayEdit(live(), from(2), soon), mayEdit(live(), from(9), soon), mayEdit(live(), from(1, 6), soon)]).toEqual([true, false, false, false, false])
  // One's own messages and those of one's bots, for a while.
  expect([1, 9, 2].map((id) => mayDelete(live(), from(id), soon))).toEqual([true, true, false])
  expect([1, 9].map((id) => mayDelete(live(), from(id), late))).toEqual([false, false])
  // Those of everyone, always.
  expect([mayDelete(live({ me: 3 }), from(1), late), mayDelete(live({ me: 3 }), from(1, 6), late)]).toEqual([true, false])
  // A channel can allow more.
  expect(mayDelete(live({ channels: new Map([[5, { deleteAny: 10 }]]) }), from(2), late)).toBe(true)
})
