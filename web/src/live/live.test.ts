import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { useSessionStore } from '../stores/session'
import { useLiveStore } from './live'

const channel = (id: number, more = {}) => ({ stream_id: id, name: `c${id}`, is_muted: false, pin_to_top: false, ...more })
const state = {
  result: 'success', queue_id: 'q', last_event_id: 0,
  subscriptions: [channel(1), channel(2, { is_muted: true })], unsubscribed: [], never_subscribed: [channel(3)],
  realm_users: [{ user_id: 1, full_name: 'Ada' }, { user_id: 2, full_name: 'Noam' }], realm_non_active_users: [{ user_id: 3, full_name: 'Mei' }], cross_realm_bots: [{ user_id: 4, full_name: 'Notification Bot' }],
  user_topics: [{ stream_id: 2, topic_name: 'Plan', visibility_policy: 3 }],
  recent_private_conversations: [{ user_ids: [2], max_message_id: 5 }],
  unread_msgs: { pms: [{ other_user_id: 3, unread_message_ids: [4] }], huddles: [{ user_ids_string: '1,2,3', unread_message_ids: [6] }], streams: [{ stream_id: 1, topic: 'Plan', unread_message_ids: [7, 8] }], old_unreads_missing: false },
}
let give: (events: object[]) => void
let topics: (list: object[]) => void
let left: object[] = []
let renewed: object[] = []

beforeEach(async () => {
  setActivePinia(createPinia())
  vi.stubGlobal('fetch', vi.fn((url: string) => {
    if (url.includes('/register')) return Promise.resolve(Response.json(state))
    if (url.includes('/json/messages')) return Promise.resolve(Response.json({ result: 'success', messages: left }))
    if (url.includes('/json/reminders')) return Promise.resolve(Response.json({ result: 'success', reminders: renewed }))
    if (url.includes('/topics')) return new Promise((resolve) => (topics = (list) => resolve(Response.json({ result: 'success', topics: list }))))
    return new Promise((resolve) => (give = (events) => resolve(Response.json({ result: 'success', events }))))
  }))
  const session = useSessionStore()
  session.user = { userId: 1, displayName: 'Ada', active: true }
  session.status = 'signedIn'
  const live = useLiveStore()
  await vi.waitFor(() => expect(live.ready).toBe(true))
})
afterEach(() => {
  useSessionStore().status = 'signedOut'
  vi.unstubAllGlobals()
})

let last = 0
async function happen(...events: object[]) {
  const before = give
  give(events.map((e) => ({ id: ++last, ...e })))
  await vi.waitFor(() => expect(give).not.toBe(before))
}
const counts = () => Object.fromEntries([...useLiveStore().unread.places.values()].map((p) => [p.key, p.ids.size]))
const message = (id: number, more: object, flags: string[] = []) => ({ type: 'message', flags, message: { id, sender_id: 2, flags: [], ...more } })
const inTopic = (id: number, stream: number, subject: string, flags?: string[]) => message(id, { stream_id: stream, subject, display_recipient: 'c' }, flags)

it('counts what the state and each event say', async () => {
  const live = useLiveStore()
  expect(live.people.get(4)).toBe('Notification Bot')
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, 'c1 plan': 2 })
  expect([...live.conversations.keys()].sort()).toEqual(['2', '2,3', '3'])
  await happen(inTopic(9, 1, 'PLAN'), inTopic(10, 1, 'Other', ['read']), inTopic(11, 3, 'Not mine'), message(12, { display_recipient: [{ id: 1 }, { id: 2 }] }))
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, 'c1 plan': 3, d2: 1 })
  await happen({ type: 'update_message_flags', op: 'add', flag: 'read', all: false, messages: [7, 8, 12, 99] }, { type: 'update_message_flags', op: 'add', flag: 'starred', all: false, messages: [9] })
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, 'c1 plan': 1 })
  await happen({ type: 'update_message_flags', op: 'remove', flag: 'read', all: false, messages: [2, 7], message_details: { 2: { type: 'private', user_ids: [] }, 7: { type: 'stream', stream_id: 1, topic: 'Plan' } } })
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, 'c1 plan': 2, d1: 1 })
  await happen({ type: 'subscription', op: 'remove', subscriptions: [{ stream_id: 1, name: 'c1' }] })
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, d1: 1 })
  await happen({ type: 'update_message_flags', op: 'add', flag: 'read', all: true, messages: [] })
  expect(counts()).toEqual({})
})

it('knows what is muted', async () => {
  const live = useLiveStore()
  const muted = () => [live.isMuted(1, 'Plan'), live.isMuted(2, 'plan'), live.isMuted(2, 'Other')]
  expect(muted()).toEqual([false, false, true])
  await happen({ type: 'user_topic', stream_id: 1, topic_name: 'plan', visibility_policy: 1 }, { type: 'user_topic', stream_id: 2, topic_name: 'Plan', visibility_policy: 0 }, { type: 'subscription', op: 'update', stream_id: 2, property: 'is_muted', value: true })
  expect(muted()).toEqual([true, true, true])
  await happen({ type: 'subscription', op: 'update', stream_id: 2, property: 'is_muted', value: false })
  expect(muted()).toEqual([true, false, false])
})

it('keeps topics that change while it asks for them, and none of a channel that is gone', async () => {
  const live = useLiveStore()
  let asking = live.loadTopics(1)
  await happen(inTopic(20, 1, 'PLAN'))
  topics([{ name: 'Plan', max_id: 8 }, { name: '', max_id: 3 }])
  await asking
  expect([...live.topics.get(1)!.values()]).toEqual([{ name: 'PLAN', last: 20 }, { name: '', last: 3 }])
  asking = live.loadTopics(3)
  await nextTick()
  await happen({ type: 'stream', op: 'delete', streams: [channel(3), channel(1)] })
  topics([{ name: 'Old', max_id: 1 }])
  await asking
  expect([...live.topics.keys()]).toEqual([])
})

const deleted = (id: number, topic?: string) => ({ type: 'delete_message', message_ids: [id], ...(topic === undefined ? { message_type: 'private' } : { message_type: 'stream', stream_id: 1, topic }) })

it('forgets a topic whose last message is deleted, also while topics load', async () => {
  const live = useLiveStore()
  const names = () => [...live.topics.get(1)?.values() ?? []].map((one) => `${one.name} ${one.last}`)
  const loading = live.loadTopics(1)
  const first = topics
  await happen(deleted(40, 'Lunch'))
  await vi.waitFor(() => expect(topics).not.toBe(first))
  topics([{ name: 'Plan', max_id: 8 }])
  await vi.waitFor(() => expect(names()).toEqual(['Plan 8']))
  first([{ name: 'Plan', max_id: 8 }, { name: 'Lunch', max_id: 40 }])
  await loading
  expect(names()).toEqual(['Plan 8'])
  const before = topics
  await happen(inTopic(50, 1, 'Later'), deleted(8, 'plan'))
  await vi.waitFor(() => expect(topics).not.toBe(before))
  await happen(inTopic(51, 1, 'New'))
  topics([{ name: 'Later', max_id: 50 }])
  await vi.waitFor(() => expect(names()).toEqual(['Later 50', 'New 51']))
  expect(counts()['c1 plan']).toBe(1)
})

it('moves or forgets a conversation whose newest message is deleted', async () => {
  const live = useLiveStore()
  left = [{ id: 3 }]
  await happen(deleted(5))
  await vi.waitFor(() => expect(live.conversations.get('2')?.last).toBe(3))
  left = []
  await happen(deleted(3))
  await vi.waitFor(() => expect(live.conversations.has('2')).toBe(false))
})

it('moves only existing unreads and renews the old topic when its last message leaves', async () => {
  const live = useLiveStore()
  const move = { type: 'update_message', stream_id: 1, orig_subject: 'PLAN', new_stream_id: 2, subject: '', message_ids: [8, 10] }
  await happen(move)
  expect(counts()).toMatchObject({ 'c1 plan': 1, 'c2 ': 1 })
  expect(live.topics.get(2)?.get('')?.last).toBe(10)
  expect(live.topics.get(1)?.has('plan')).toBe(true)
  topics([{ name: 'Plan', max_id: 7 }])
  await vi.waitFor(() => expect(live.topics.get(1)?.get('plan')?.last).toBe(7))
  await happen({ ...move, stream_id: 2, orig_subject: '', new_stream_id: 3 })
  expect(counts()).toEqual({ d3: 1, 'd2,3': 1, 'c1 plan': 1 })
})

it('keeps a newer destination message and replaces a stale topic response', async () => {
  const live = useLiveStore()
  await happen(inTopic(20, 1, 'Later', ['read']))
  const loading = live.loadTopics(1)
  const stale = topics
  await happen({ type: 'update_message', stream_id: 1, orig_subject: 'Plan', subject: 'Later', message_ids: [7, 8] })
  expect(live.topics.get(1)?.get('later')?.last).toBe(20)
  expect(counts()['c1 later']).toBe(2)
  topics([{ name: 'Later', max_id: 20 }])
  stale([{ name: 'Plan', max_id: 8 }])
  await loading
  expect([...live.topics.get(1)!.values()]).toEqual([{ name: 'Later', last: 20 }])
})

it('keeps what someone wants to send later, the next first', async () => {
  const live = useLiveStore()
  const later = (id: number, at: number, more = {}) => ({ scheduled_message_id: id, type: 'private', to: [2], content: 'x', rendered_content: '<p>x</p>', scheduled_delivery_timestamp: at, failed: false, ...more })
  await happen({ type: 'scheduled_messages', op: 'add', scheduled_messages: [later(1, 50)] }, { type: 'scheduled_messages', op: 'add', scheduled_messages: [later(2, 40, { type: 'stream', to: 1, topic: 'Plan' })] })
  expect(live.scheduled.map((m) => [m.id, m.view])).toEqual([[2, { kind: 'channel', channel: 1, topic: 'Plan' }], [1, { kind: 'direct', people: [2] }]])
  await happen({ type: 'scheduled_messages', op: 'update', scheduled_message: later(1, 30, { failed: true }) })
  expect(live.scheduled.map((m) => [m.id, m.failed])).toEqual([[1, true], [2, false]])
  await happen({ type: 'scheduled_messages', op: 'remove', scheduled_message_id: 1 })
  expect(live.scheduled.map((m) => m.id)).toEqual([2])
})

it('asks again for a reminder whose message is gone', async () => {
  const live = useLiveStore()
  const reminder = (id: number, message: number, html: string) => ({ reminder_id: id, reminder_target_message_id: message, rendered_content: html, scheduled_delivery_timestamp: 50 + id })
  await happen({ type: 'reminders', op: 'add', reminders: [reminder(1, 7, 'secret'), reminder(2, 8, 'other')] })
  renewed = [reminder(1, 7, 'gone'), reminder(2, 8, 'asked')]
  await happen({ type: 'delete_message', message_type: 'stream', stream_id: 1, topic: 'Plan', message_ids: [99] })
  expect(live.reminders.map((r) => r.html)).toEqual(['secret', 'other'])
  give([{ id: ++last, type: 'delete_message', message_type: 'stream', stream_id: 1, topic: 'Plan', message_ids: [7] }])
  await vi.waitFor(() => expect(live.reminders.map((r) => r.html)).toEqual(['gone', 'asked']))
})
