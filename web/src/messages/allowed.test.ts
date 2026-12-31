import { expect, it } from 'vitest'
import type { useLiveStore } from '../live/live'
import { mayDelete, mayEdit, moveRights } from './allowed'
import type { Message } from './message'

const group = (id: number, members: number[]) => ({ id, members, direct_subgroup_ids: [], deactivated: false })
const live = (more = {}) => ({
  me: 1, groups: [group(10, [1, 2]), group(11, [3]), group(12, [])], ownBots: new Set([9]), channels: new Map([[5, { archived: false }], [6, { archived: true }]]),
  realm: { allow_message_editing: true, message_content_edit_limit_seconds: 600, message_content_delete_limit_seconds: 600, can_delete_any_message_group: 11, can_delete_own_message_group: 10 }, ...more,
}) as unknown as ReturnType<typeof useLiveStore>
const from = (sender_id: number, stream_id = 5) => ({ sender_id, stream_id, subject: 'Plan', timestamp: 1000 }) as Message
const soon = 1_100_000
const late = 1_700_000

it('offers what the server allows', () => {
  expect([mayEdit(live(), from(1), soon), mayEdit(live(), from(1), late), mayEdit(live(), from(2), soon), mayEdit(live(), from(9), soon), mayEdit(live(), from(1, 6), soon)]).toEqual([true, false, false, false, false])
  // One's own messages and those of one's bots, for a while.
  expect([1, 9, 2].map((id) => mayDelete(live(), from(id), soon))).toEqual([true, true, false])
  expect([1, 9].map((id) => mayDelete(live(), from(id), late))).toEqual([false, false])
  // Those of everyone, always.
  expect([mayDelete(live({ me: 3 }), from(1), late), mayDelete(live({ me: 3 }), from(1, 6), late)]).toEqual([true, false])
  // Never a guest, unless the channel says so.
  expect([mayDelete(live({ me: 3, role: 600 }), from(1), late), mayDelete(live({ me: 3, role: 600, channels: new Map([[5, { deleteAny: 11 }]]) }), from(1), late)]).toEqual([false, true])
  // A channel can allow more.
  expect(mayDelete(live({ channels: new Map([[5, { deleteAny: 10 }]]) }), from(2), late)).toBe(true)
})

it('checks moving and resolving independently, including the destination', () => {
  const store = live({ role: 400, realm: { can_move_messages_between_channels_group: 10, move_messages_between_streams_limit_seconds: 600 } })
  store.channels.set(7, { ...store.channels.get(5)!, moveWithin: 10 })
  expect(moveRights(store, from(2), soon)).toMatchObject({ out: true, rename: false, resolve: false })
  expect(moveRights({ ...store, role: 600 } as typeof store, from(2), soon).out).toBe(false)
  expect(moveRights(store, from(2), soon, 7).rename).toBe(true)
  expect(moveRights(store, from(2), late).out).toBe(false)
  store.role = 300
  expect(moveRights(store, from(2), late).out).toBe(true)
  store.role = 200
  expect(moveRights(store, from(2), late)).toMatchObject({ rename: true, resolve: false })
  expect(moveRights(store, from(2, 6), soon).move).toBe(false)
  expect(moveRights(store, from(2, 0), soon).move).toBe(false)
  store.role = 400
  Object.assign(store.channels.get(5)!, { administer: 10, resolve: 10 })
  expect(moveRights(store, from(2), soon)).toMatchObject({ rename: true, resolve: true })
  expect(moveRights(store, from(2), late).resolve).toBe(true)
})

it('allows whole-topic resolution after the rename limit but never for an unnamed topic', () => {
  const store = live({ role: 400, realm: { can_move_messages_between_topics_group: 10, move_messages_within_stream_limit_seconds: 600, can_resolve_topics_group: 10 } })
  expect(moveRights(store, from(1), late)).toMatchObject({ move: false, resolve: true })
  expect(moveRights(store, { ...from(1), subject: '' }, soon)).toMatchObject({ move: true, resolve: false })
})
