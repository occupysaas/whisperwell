import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import { readDrafts } from './drafts'
import { fromServer, toServer, type RawDraft } from './sync'
import { useWritingStore } from './writing'

// A server with drafts, whose answers can fail.
let kept: Map<number, RawDraft>
let asked: string[]
let answer: () => Promise<number>
let events: (...list: object[]) => void
let settings: Record<string, unknown>
let next = 0
let last = 0
const now = () => Math.floor(Date.now() / 1000)
const raw = (id: number, content: string, more: Partial<RawDraft> = {}): RawDraft => ({ id, type: 'stream', to: [1], topic: 'Plan', content, timestamp: now(), ...more })

async function begin(stored: object = {}) {
  localStorage.setItem('whisperwell.drafts.1', JSON.stringify(stored))
  const session = useSessionStore()
  session.user = { userId: 1, displayName: 'Ada', active: true }
  session.status = 'signedIn'
  const live = useLiveStore()
  await vi.waitFor(() => expect(live.ready).toBe(true))
  return useWritingStore()
}
beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  kept = new Map()
  asked = []
  settings = {}
  answer = () => Promise.resolve(200)
  next = 10
  last = 0
  setActivePinia(createPinia())
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes('/register')) return Response.json({ result: 'success', queue_id: 'q', last_event_id: 0, subscriptions: [{ stream_id: 1, name: 'c1' }], unsubscribed: [], never_subscribed: [], realm_users: [{ user_id: 1, full_name: 'Ada' }], realm_non_active_users: [], cross_realm_bots: [], user_topics: [], recent_private_conversations: [], unread_msgs: { pms: [], huddles: [], streams: [] }, max_message_id: 10, max_message_length: 100, user_settings: settings, drafts: [...kept.values()] })
    if (url.includes('/events')) return new Promise((resolve) => (events = (...list) => resolve(Response.json({ result: 'success', events: list.map((e) => ({ id: ++last, ...e })) }))))
    if (!url.includes('/drafts')) return Response.json({ result: 'success' })
    const form = init?.body as URLSearchParams | undefined
    const id = Number(/drafts\/(\d+)/.exec(url)?.[1])
    asked.push(`${init?.method} ${id || ''}`.trim())
    const status = await answer()
    if (status !== 200) return Response.json({ result: 'error', msg: 'No.' }, { status })
    if (init?.method === 'GET') return Response.json({ result: 'success', drafts: [...kept.values()] })
    if (init?.method === 'POST') {
      const one = { ...(JSON.parse(form!.get('drafts')!) as RawDraft[])[0]!, id: ++next }
      kept.set(one.id, { ...one, timestamp: Math.floor(one.timestamp) })
      return Response.json({ result: 'success', ids: [one.id] })
    }
    if (!kept.has(id)) return Response.json({ result: 'error', msg: 'Draft does not exist' }, { status: 404 })
    if (init?.method === 'DELETE') kept.delete(id)
    else kept.set(id, { ...(JSON.parse(form!.get('draft')!) as RawDraft), id })
    return Response.json({ result: 'success' })
  }))
})
afterEach(() => {
  useSessionStore().status = 'signedOut'
  vi.unstubAllGlobals()
  vi.useRealTimers()
})
const pass = (time = 2100) => vi.advanceTimersByTimeAsync(time)
const texts = () => [...kept.values()].map((d) => d.content)

it('knows a place from what the server has', () => {
  expect(toServer('c1 plan', { text: 'x', name: 'Plan', at: 1 })).toEqual({ type: 'stream', to: [1], topic: 'Plan' })
  expect(toServer('c1 plan b', { text: 'x', name: 'Other', at: 1 })).toEqual({ type: 'stream', to: [1], topic: 'plan b' })
  expect(toServer('c1', { text: 'x', topic: 'Tea', at: 1 })).toEqual({ type: 'stream', to: [1], topic: 'Tea' })
  expect(toServer('d2,3', { text: 'x', at: 1 })).toEqual({ type: 'private', to: [2, 3], topic: '' })
  expect([raw(1, ''), raw(1, '', { topic: '' }), raw(1, '', { type: 'private', to: [3, 2] }), raw(1, '', { type: 'private', to: [1] }), raw(1, '', { type: '', to: [] })].map((r) => fromServer(r, 1))).toEqual(['c1 plan', 'c1', 'd2,3', 'd1', undefined])
})

it('saves a draft once after the last change, then changes and deletes the same one', async () => {
  const writing = await begin()
  writing.write('c1 plan', { text: 'H', name: 'Plan' })
  await pass(1500)
  writing.write('c1 plan', { text: 'Hello' })
  await pass(1500)
  expect(asked).toEqual([])
  await pass()
  expect(kept.get(11)).toMatchObject({ content: 'Hello', topic: 'Plan', to: [1] })
  writing.write('c1 plan', { text: 'Hello ' })
  await pass()
  // Its own event, and a late one about the change before, change nothing in the box.
  events({ type: 'drafts', op: 'update', draft: { ...kept.get(11), content: 'Hello' } }, { type: 'drafts', op: 'update', draft: raw(11, 'H', { timestamp: now() - 60 }) })
  await pass()
  expect(writing.drafts['c1 plan']!.text).toBe('Hello ')
  writing.write('c1 plan', { text: '' })
  await pass()
  expect(asked).toEqual(['POST', 'PATCH 11', 'DELETE 11'])
  expect(readDrafts(1)).toEqual({})
})

it('takes what other devices change, but not while someone writes here', async () => {
  kept.set(5, raw(5, 'from the phone'))
  const writing = await begin()
  expect(writing.drafts['c1 plan']!.text).toBe('from the phone')
  await pass()
  events({ type: 'drafts', op: 'update', draft: raw(5, 'more') }, { type: 'drafts', op: 'add', drafts: [raw(6, 'psst', { type: 'private', to: [2], topic: '' })] })
  await vi.waitFor(() => expect(writing.drafts.d2?.text).toBe('psst'))
  expect(writing.drafts['c1 plan']!.text).toBe('more')
  writing.write('c1 plan', { text: 'mine' })
  events({ type: 'drafts', op: 'update', draft: raw(5, 'theirs', { timestamp: now() + 5 }) }, { type: 'drafts', op: 'remove', draft_id: 6 })
  await vi.waitFor(() => expect(writing.drafts.d2).toBeUndefined())
  expect(writing.drafts['c1 plan']!.text).toBe('mine')
  await pass()
  expect(texts()).toEqual(['mine'])
  // It moved to another topic there.
  events({ type: 'drafts', op: 'update', draft: raw(5, 'mine', { topic: 'Tea', timestamp: now() + 5 }) })
  await vi.waitFor(() => expect(writing.drafts['c1 tea']?.text).toBe('mine'))
  expect(writing.drafts['c1 plan']).toBeUndefined()
})

it('goes on here with a draft that was deleted elsewhere', async () => {
  kept.set(5, raw(5, 'old'))
  const writing = await begin()
  writing.write('c1 plan', { text: 'old and new' })
  kept.clear()
  events({ type: 'drafts', op: 'remove', draft_id: 5 })
  await pass()
  expect(asked).toEqual(['POST'])
  expect(texts()).toEqual(['old and new'])
  // Also if the event didn't come yet.
  kept.clear()
  writing.write('c1 plan', { text: 'newer' })
  await pass()
  await pass()
  expect(texts()).toEqual(['newer'])
})

it('catches up after a time without the page or the server', async () => {
  const at = Date.now()
  const old = (n: number) => at - n * 60_000
  kept.set(1, raw(1, 'theirs', { topic: 'a', timestamp: now() - 60 })).set(2, raw(2, 'theirs', { topic: 'b', timestamp: now() - 600 })).set(3, raw(3, 'sent', { topic: 'c' })).set(4, raw(4, 'theirs', { topic: 'd' })).set(6, raw(6, 'theirs', { topic: 'f', timestamp: now() - 600 }))
  const writing = await begin({
    'c1 a': { text: 'mine', at: old(5), id: 1, saved: old(9) }, // changed in both, later there
    'c1 b': { text: 'mine', at: old(5), id: 2, saved: old(12) }, // later here
    'c1 c': { text: '', at, id: 3, saved: old(9) }, // sent here, and not deleted yet
    'c1 d': { text: 'stale', at: old(9), id: 4, saved: old(9) },
    'c1 e': { text: 'gone', at: old(9), id: 5, saved: old(9) }, // deleted elsewhere
    'c1 f': { text: 'mine', at: old(5) }, // begun in both
    'c1 g': { text: 'alone', at: old(5) }, // from before the server kept drafts
  })
  expect(Object.fromEntries(Object.entries(writing.drafts).map(([p, d]) => [p, d.text]))).toEqual({ 'c1 a': 'theirs', 'c1 b': 'mine', 'c1 c': '', 'c1 d': 'theirs', 'c1 f': 'mine', 'c1 g': 'alone' })
  await pass()
  expect(asked.sort()).toEqual(['DELETE 3', 'PATCH 2', 'PATCH 6', 'POST'])
  expect(texts().sort()).toEqual(['alone', 'mine', 'mine', 'theirs', 'theirs'])
})

it('tries again after a failure, and keeps what is refused or too long', async () => {
  const writing = await begin()
  answer = () => Promise.reject(new TypeError('offline'))
  writing.write('c1 plan', { text: 'Hello' })
  await pass()
  expect(readDrafts(1)['c1 plan']!.text).toBe('Hello')
  answer = () => Promise.resolve(200)
  await pass(31_000)
  expect(asked).toEqual(['POST', 'GET', 'POST'])
  answer = () => Promise.resolve(400)
  writing.write('c1 plan', { text: 'Hello again' })
  await pass()
  await pass(60_000)
  expect(asked).toEqual(['POST', 'GET', 'POST', 'PATCH 11'])
  // The next change goes to the same one, unless it's too long. That isn't taken for saved.
  answer = () => Promise.resolve(200)
  writing.write('c1 plan', { text: 'Once more' })
  await pass()
  expect(texts()).toEqual(['Once more'])
  writing.write('c1 plan', { text: 'x'.repeat(101) })
  await pass()
  expect(asked).toHaveLength(5)
  expect(readDrafts(1)['c1 plan']).toMatchObject({ id: 11, text: 'x'.repeat(101) })
  expect(readDrafts(1)['c1 plan']!.saved).not.toBe(readDrafts(1)['c1 plan']!.at)
})

it('leaves drafts in this browser when someone turns it off', async () => {
  const writing = await begin()
  writing.write('c1 plan', { text: 'Hello' })
  await pass()
  kept.clear()
  settings.enable_drafts_synchronization = false
  events({ type: 'user_settings', op: 'update', property: 'enable_drafts_synchronization', value: false })
  await pass(100)
  writing.write('c1 plan', { text: 'Hello there' })
  await pass()
  expect(asked).toEqual(['POST'])
  expect(readDrafts(1)['c1 plan']).toMatchObject({ text: 'Hello there' })
  kept.set(7, raw(7, 'elsewhere', { topic: 'Tea' }))
  answer = () => Promise.reject(new TypeError('offline'))
  events({ type: 'user_settings', op: 'update', property: 'enable_drafts_synchronization', value: true })
  await pass()
  answer = () => Promise.resolve(200)
  await pass(31_000)
  await pass()
  expect(writing.drafts['c1 tea']!.text).toBe('elsewhere')
  expect(texts().sort()).toEqual(['Hello there', 'elsewhere'])
})

it('sends the last change when the page closes', async () => {
  const writing = await begin()
  writing.write('c1 plan', { text: 'Hello' })
  dispatchEvent(new PageTransitionEvent('pagehide'))
  await pass(10)
  expect(texts()).toEqual(['Hello'])
})

it('sends the last change before someone signs out', async () => {
  const writing = await begin()
  writing.write('c1 plan', { text: 'Hello' })
  vi.spyOn(api, 'DELETE').mockImplementation(() => {
    asked.push('sign out')
    return Promise.resolve({ data: {}, response: new Response() }) as never
  })
  await useSessionStore().signOut()
  expect(asked).toEqual(['POST', 'sign out'])
  expect(localStorage.getItem('whisperwell.drafts.1')).toBeNull()
})

/** Lets the server do what it's asked, and keeps its next answer until later. */
function hold() {
  let release = () => {}
  const real = fetch
  let first = true
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const result = await real(url, init)
    if (!url.includes('/drafts') || !first) return result
    first = false
    return new Promise((resolve, reject) => {
      release = () => resolve(result)
      init?.signal?.addEventListener('abort', () => reject(new DOMException('', 'AbortError')))
    })
  }))
  return () => release()
}

it('doesn’t bring back a message that was sent while its draft was being saved', async () => {
  const writing = await begin()
  const release = hold()
  writing.write('c1 plan', { text: 'Hello' })
  await pass()
  writing.write('c1 plan', { text: '' })
  writing.save()
  expect(readDrafts(1)['c1 plan']).toMatchObject({ text: '', making: { text: 'Hello', place: 'c1 plan' } }) // also after a restart
  events({ type: 'drafts', op: 'add', drafts: [kept.get(11)!] })
  await pass(50)
  expect(writing.drafts['c1 plan']!.text).toBe('')
  release()
  await pass()
  await pass()
  expect(asked).toEqual(['POST', 'DELETE 11'])
  expect(readDrafts(1)).toEqual({})
})

it('finds the draft whose answer was lost, rather than saving it twice', async () => {
  const writing = await begin()
  const real = fetch
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const result = await real(url, init)
    if (init?.method === 'POST' && url.endsWith('/drafts')) throw new TypeError('offline')
    return result
  }))
  writing.write('c1 plan', { text: 'Hello' })
  await pass()
  writing.write('c1 plan', { text: 'Hello there' })
  await pass()
  expect(asked).toEqual(['POST', 'GET', 'PATCH 11'])
  expect(texts()).toEqual(['Hello there'])
})

it('ignores an answer from before it was turned off', async () => {
  const writing = await begin()
  const release = hold()
  writing.write('c1 plan', { text: 'Hello' })
  await pass()
  kept.clear()
  events({ type: 'user_settings', op: 'update', property: 'enable_drafts_synchronization', value: false })
  await pass(50)
  release()
  await pass(50)
  expect(readDrafts(1)['c1 plan']!.id).toBeUndefined()
  events({ type: 'user_settings', op: 'update', property: 'enable_drafts_synchronization', value: true })
  await pass()
  await pass()
  expect(writing.drafts['c1 plan']!.text).toBe('Hello')
  expect(texts()).toEqual(['Hello'])
})

it('leaves alone what someone is writing, and takes what is newer than an old change', async () => {
  const writing = await begin()
  writing.write('c1 plan', { text: 'typing' })
  events({ type: 'drafts', op: 'add', drafts: [raw(5, 'theirs', { timestamp: now() + 60 })] })
  await pass(50)
  expect(writing.drafts['c1 plan']!.text).toBe('typing')
  answer = () => Promise.reject(new TypeError('offline'))
  writing.write('d2', { text: 'old' })
  await pass(15_000)
  events({ type: 'drafts', op: 'add', drafts: [raw(6, 'newer', { type: 'private', to: [2], topic: '' })] })
  await pass(50)
  // It can't know yet whether its own was saved, so the later one of both stays.
  expect(writing.drafts.d2!.text).toBe('newer')
})

it('doesn’t let one that fails hold up the others', async () => {
  const writing = await begin()
  answer = () => Promise.reject(new TypeError('offline'))
  writing.write('c1 a', { text: 'fails' })
  await pass(1900)
  writing.write('c1 b', { text: 'works' })
  await pass(200)
  answer = () => Promise.resolve(200)
  await pass(2000)
  expect(texts()).toEqual(['works'])
})

it('keeps every change that the server doesn’t know yet', async () => {
  const at = Date.now()
  const many = Object.fromEntries(Array.from({ length: 150 }, (_, n) => [`c1 ${n}`, { text: 'x', at: at - n, id: n + 1, saved: n < 120 ? at - n : 1 }]))
  localStorage.setItem('whisperwell.drafts.1', JSON.stringify(many))
  expect(Object.keys(readDrafts(1))).toHaveLength(130)
})

it('doesn’t take a draft of another device for its own, and finds its own after a change of topic', async () => {
  const writing = await begin()
  const release = hold()
  writing.write('c1', { text: 'mine', topic: 'A' })
  await pass()
  const own = kept.get(11)!
  writing.write('c1', { text: '', topic: 'B' })
  events({ type: 'drafts', op: 'add', drafts: [{ ...own, id: 9, content: 'theirs' }] }, { type: 'drafts', op: 'add', drafts: [own] })
  await pass(50)
  expect(writing.drafts['c1 a']!.text).toBe('theirs')
  expect(writing.drafts.c1!.text).toBe('')
  release()
  await pass()
  await pass()
  expect(asked).toEqual(['POST', 'DELETE 11'])
})
