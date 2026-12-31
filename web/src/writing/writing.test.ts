import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import { forgetDrafts, readDrafts, saveDraft } from './drafts'
import { useWritingStore } from './writing'

// The server's answers, one by one.
let sent: { form: URLSearchParams; answer: (body: object, status?: number) => void; fail: () => void }[]
let events: (list: object[]) => void
let stored: object[]
let last = 0
const topic = { kind: 'channel', channel: 1, topic: 'Plan' } as const
const place = 'c1 plan'

beforeEach(async () => {
  vi.useFakeTimers()
  localStorage.clear()
  sent = []
  stored = []
  last = 0
  setActivePinia(createPinia())
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    if (url.includes('/register')) return Promise.resolve(Response.json({ result: 'success', queue_id: 'q', last_event_id: 0, subscriptions: [{ stream_id: 1, name: 'c1' }], unsubscribed: [], never_subscribed: [], realm_users: [{ user_id: 1, full_name: 'Ada' }], realm_non_active_users: [], cross_realm_bots: [], user_topics: [], recent_private_conversations: [], unread_msgs: { pms: [], huddles: [], streams: [] }, max_message_id: 10, max_file_upload_size_mib: 1 }))
    if (url.includes('/events')) return new Promise((resolve) => (events = (list) => resolve(Response.json({ result: 'success', events: list.map((e) => ({ id: ++last, ...e })) }))))
    if (init?.method === 'POST' && url.endsWith('/messages')) {
      return new Promise((resolve, reject) => sent.push({ form: init.body as URLSearchParams, answer: (body, status = 200) => resolve(Response.json(body, { status })), fail: () => reject(new TypeError('offline')) }))
    }
    if (/\/messages\/\d+/.test(url)) return Promise.resolve(Response.json({ result: 'success', message: stored[0] }))
    return Promise.resolve(Response.json({ result: 'success', messages: stored }))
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
  vi.useRealTimers()
})
const message = (id: number, content: string) => ({ id, sender_id: 1, type: 'channel', stream_id: 1, display_recipient: 'c1', subject: 'Plan', content, flags: ['read'] })

it('shows a message until its event comes, and sends it once', async () => {
  const writing = useWritingStore()
  writing.write(place, { text: 'Hello' })
  writing.send(topic, place, 'Hello')
  expect(writing.drafts[place]!.text).toBe('')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  expect(sent[0]!.form.get('queue_id')).toBe('q')
  events([{ type: 'message', message: message(11, '<p>Hello</p>'), flags: ['read'], local_message_id: sent[0]!.form.get('local_id') }])
  await vi.waitFor(() => expect(writing.sending).toEqual([]))
  sent[0]!.answer({ result: 'success', id: 11 })
  await vi.advanceTimersByTimeAsync(10_000)
  expect(sent).toHaveLength(1)
})

it('puts the text back with the reason, before what was typed since', async () => {
  const writing = useWritingStore()
  writing.send(topic, place, 'First')
  writing.write(place, { text: 'Second' })
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  sent[0]!.answer({ result: 'error', msg: 'No.' }, 400)
  await vi.waitFor(() => expect(writing.refusals[place]).toBe('No.'))
  expect(writing.drafts[place]!.text).toBe('First\n\nSecond')
  expect(writing.sending).toEqual([])
})

it('keeps the order of a place, and finds what arrived without an answer', async () => {
  const writing = useWritingStore()
  writing.send(topic, place, 'One')
  writing.send(topic, place, 'Two')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  stored = [message(12, 'One')]
  sent[0]!.fail()
  await vi.waitFor(() => expect(writing.sending[0]!.state).toBe('checking'))
  await vi.advanceTimersByTimeAsync(3000)
  await vi.waitFor(() => expect(writing.sending.map((s) => s.text)).toEqual(['Two']))
  expect(sent.map((s) => s.form.get('content'))).toEqual(['One', 'Two'])
})

it('sends again only when someone chooses it', async () => {
  const writing = useWritingStore()
  writing.send(topic, place, 'One')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  sent[0]!.fail()
  await vi.waitFor(() => expect(writing.sending[0]!.state).toBe('checking'))
  await vi.advanceTimersByTimeAsync(60_000)
  expect(writing.sending[0]!.state).toBe('unsure')
  expect(sent).toHaveLength(1)
  writing.again(writing.sending[0]!)
  await vi.waitFor(() => expect(sent).toHaveLength(2))
})

it('keeps drafts of a session that ended, and forgets them on signing out', async () => {
  const writing = useWritingStore()
  writing.write(place, { text: 'Half' })
  useSessionStore().status = 'signedOut'
  await vi.waitFor(() => expect(readDrafts(1)[place]?.text).toBe('Half'))
  forgetDrafts(1)
  saveDraft(1, place, { text: 'late', at: Date.now() })
  expect(readDrafts(1)).toEqual({})
})

it('takes what another tab wrote, if it is newer', () => {
  const writing = useWritingStore()
  writing.write('d2', { text: 'mine' })
  writing.write('d4', { text: 'mine' })
  const at = Date.now()
  localStorage.setItem('whisperwell.drafts.1', JSON.stringify({ d2: { text: 'theirs', at: at - 1 }, d3: { text: 'other', at }, d4: { text: 'theirs', at: at + 1 } }))
  dispatchEvent(new StorageEvent('storage', { key: 'whisperwell.drafts.1' }))
  expect(['d2', 'd3', 'd4'].map((place) => writing.drafts[place]!.text)).toEqual(['mine', 'other', 'theirs'])
})

it('keeps the text of a message when the session ends before its answer', async () => {
  const writing = useWritingStore()
  writing.send(topic, place, 'Meet at 5')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  sent[0]!.fail()
  await vi.waitFor(() => expect(writing.sending[0]!.state).toBe('checking'))
  useSessionStore().status = 'signedOut'
  useSessionStore().user = undefined
  await vi.advanceTimersByTimeAsync(60_000)
  expect(readDrafts(1)[place]?.text).toBe('Meet at 5')
})

it('doesn’t take a second message with the same text for the first', async () => {
  const writing = useWritingStore()
  writing.send(topic, place, 'OK')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  sent[0]!.fail()
  await vi.waitFor(() => expect(writing.sending[0]!.state).toBe('checking'))
  writing.send(topic, place, 'OK')
  await vi.waitFor(() => expect(sent).toHaveLength(2))
  stored = [message(12, 'OK')]
  await vi.advanceTimersByTimeAsync(3000)
  expect(writing.sending).toHaveLength(2)
  sent[1]!.answer({ result: 'success', id: 12 })
  await vi.advanceTimersByTimeAsync(60_000)
  expect(writing.sending.map((s) => s.state)).toEqual(['unsure'])
})

it('takes a draft and what is on its way along with a topic', async () => {
  const writing = useWritingStore()
  const next = { kind: 'channel', channel: 1, topic: 'Next' } as const
  writing.send(topic, place, 'First')
  writing.send(topic, place, 'Second')
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  writing.write(place, { text: 'Draft' })
  writing.follow(topic, next)
  expect(writing.sending.map((s) => s.view)).toEqual([next, next])
  expect(writing.drafts[place]!.text).toBe('')
  sent[0]!.answer({ result: 'error', code: 'BAD_REQUEST', msg: 'No' }, 400)
  await vi.waitFor(() => expect(sent).toHaveLength(2))
  expect(sent[1]!.form.get('topic')).toBe('Next')
  expect(writing.drafts['c1 next']!.text).toBe('First\n\nDraft')
  expect(writing.refusals['c1 next']).toBe('No')
})
