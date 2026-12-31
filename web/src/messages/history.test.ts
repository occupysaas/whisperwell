import { expect, it } from 'vitest'
import { most, useHistory, type Load, type Question } from './history'
import { byEmoji, type Message } from './message'
import { rowsOf } from './rows'

const message = (id: number, more: Partial<Message> = {}): Message => ({
  id, type: 'stream', sender_id: 1, sender_full_name: 'Mei', stream_id: 1, subject: 'Plan', display_recipient: 'lobby', content: '', timestamp: id, flags: ['read'], ...more,
})

/** A server with messages 1 to n, of which those after `read` are unread. */
function server(n: number, read = n) {
  const all = Array.from({ length: n }, (_, i) => message(i + 1, { flags: i < read ? ['read'] : [] }))
  const state = { fail: false, hold: undefined as Promise<void> | undefined, asked: [] as Question[] }
  const load: Load = async (q) => {
    state.asked.push(q)
    const now = [...all]
    await state.hold
    if (state.fail) throw new Error('lost')
    const anchor = q.anchor === 'newest' ? Infinity : q.anchor === 'first_unread' ? now.find((m) => !m.flags.length)?.id ?? Infinity : q.anchor
    const before = now.filter((m) => m.id < anchor)
    const after = now.filter((m) => m.id > anchor)
    return {
      messages: [...before.slice(-q.before || before.length), ...(q.without ? [] : now.filter((m) => m.id === anchor)), ...after.slice(0, q.after)],
      anchor, oldest: q.before >= before.length, newest: q.after >= after.length,
    }
  }
  return { all, state, load }
}
const ids = (h: ReturnType<typeof useHistory>) => h.messages.value.map((m) => m.id)
const run = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => from + i)

it('opens at the first unread message', async () => {
  const h = useHistory(server(1000, 600).load)
  expect(await h.open('first_unread')).toBe(601)
  expect(ids(h)).toEqual(run(551, 651))
  expect(h.firstUnread.value).toBe(601)
  expect([h.oldest.value, h.newest.value]).toEqual([false, false])
})

it('goes through everything both ways, with a limit and without gaps', async () => {
  const h = useHistory(server(1000).load)
  await h.open('newest')
  const seen = new Set(ids(h))
  for (const end of ['older', 'newer'] as const) {
    for (let i = 0; i < 20; i++) {
      await h.more(end)
      const now = ids(h)
      expect(now.length).toBeLessThanOrEqual(most)
      expect(now).toEqual(run(now[0]!, now.at(-1)!))
      now.forEach((id) => seen.add(id))
    }
    expect(end === 'older' ? h.oldest.value : h.newest.value).toBe(true)
    expect(end === 'older' ? h.newest.value : h.oldest.value).toBe(false)
  }
  expect(seen.size).toBe(1000)
})

it('adds a new message only at the newest end, and once', async () => {
  const s = server(300)
  const h = useHistory(s.load)
  await h.open(100)
  h.arrive(message(301), false)
  expect(ids(h).at(-1)).toBe(150)
  await h.open('newest')
  h.arrive(message(301), false)
  h.arrive(message(301), false)
  expect(ids(h).slice(-2)).toEqual([300, 301])
})

it('keeps what arrives while an answer is on its way', async () => {
  const s = server(120)
  const h = useHistory(s.load)
  let go = () => {}
  const held = () => (s.state.hold = new Promise((resolve) => (go = resolve)))
  held()
  const opening = h.open('newest')
  h.arrive(message(121, { flags: [] }), false)
  h.flag(new Set([121]), 'read', true)
  go()
  await opening
  expect(h.messages.value.at(-1)).toMatchObject({ id: 121, flags: ['read'] })

  s.state.hold = undefined
  await h.open(10)
  held()
  const loading = h.more('newer')
  h.arrive(message(122), false)
  go()
  await loading
  expect(h.newest.value).toBe(true)
  expect(ids(h)).toEqual([...run(1, 120), 122])
})

it('takes nothing into another view', async () => {
  const s = server(120)
  const h = useHistory(s.load)
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  const first = h.open('newest')
  h.arrive(message(500), false)
  h.reset()
  s.state.hold = undefined
  await h.open('newest')
  go()
  await first
  expect(ids(h).at(-1)).toBe(120)
})

it('loses nothing that happens while it asks again', async () => {
  const s = server(300)
  const h = useHistory(s.load)
  await h.open('newest')
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  const asking = h.refresh(280)
  h.arrive(message(301, { flags: [] }), false)
  h.flag(new Set([290, 301]), 'starred', true)
  await h.more('older') // waits until it's done
  expect(s.state.asked).toHaveLength(2)
  go()
  await asking
  expect(h.messages.value.filter((m) => m.flags.includes('starred')).map((m) => m.id)).toEqual([290, 301])
  expect(ids(h)).toEqual(run(80, 301))
})

it('forgets what happened during a request that failed', async () => {
  const s = server(150, 100)
  const h = useHistory(s.load)
  await h.open(20)
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  s.state.fail = true
  const asking = h.more('newer')
  h.flag('all', 'read', true)
  go()
  await asking
  s.state.hold = undefined
  s.state.fail = false
  h.retry()
  await h.more('newer')
  // The server is asked again, and knows better.
  expect(h.messages.value.find((m) => m.id === 120)?.flags).toEqual([])
})

it('keeps a message unread that came after everything was read', async () => {
  const s = server(10)
  const h = useHistory(s.load)
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  s.all.push(message(11, { flags: [] }))
  const opening = h.open('newest')
  h.flag('all', 'read', true)
  h.arrive(message(11, { flags: [] }), false)
  go()
  await opening
  expect(h.messages.value.at(-1)).toMatchObject({ id: 11, flags: [] })
})

it('says when asking again fails, but not in another view', async () => {
  const s = server(300)
  const h = useHistory(s.load)
  await h.open('newest')
  s.state.fail = true
  await h.refresh(280)
  expect(h.status.value).toBe('failed')

  s.state.fail = false
  await h.open('newest')
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  const asking = h.refresh(280)
  h.reset()
  s.state.hold = undefined
  await h.open(100)
  s.state.fail = true
  go()
  await asking
  expect([h.status.value, ids(h)[0]]).toEqual(['ready', 50])
})

it('never drops what someone reads when a message arrives', async () => {
  const h = useHistory(server(1000).load)
  await h.open('newest')
  for (let i = 0; i < 4; i++) await h.more('older')
  expect(h.messages.value).toHaveLength(most)
  await h.open('newest', 200)
  while (h.messages.value.length < most) await h.more('older')
  h.newest.value = true
  const first = ids(h)[0]!
  h.arrive(message(1001), false, first + 5)
  expect([ids(h)[0], h.newest.value]).toEqual([first, false])
  h.newest.value = true
  h.arrive(message(1001), false, first + 300)
  expect([ids(h)[0], ids(h).at(-1)]).toEqual([first + 1, 1001])
})

it('forgets the answer for a view that was left', async () => {
  const s = server(300)
  const h = useHistory(s.load)
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  const first = h.open(50)
  s.state.hold = undefined
  await h.open('newest')
  go()
  expect(await first).toBeUndefined()
  expect(ids(h).at(-1)).toBe(300)
})

it('stops after a failure until someone tries again', async () => {
  const s = server(300)
  const h = useHistory(s.load)
  await h.open('newest')
  s.state.fail = true
  await h.more('older')
  await h.more('older')
  expect([s.state.asked.length, h.stuck.value]).toEqual([2, true])
  s.state.fail = false
  h.retry()
  await h.more('older')
  expect(ids(h)).toEqual(run(151, 300))
})

it('moves the line to what arrives while nobody looks', async () => {
  const h = useHistory(server(10).load)
  await h.open('first_unread')
  expect(h.firstUnread.value).toBeUndefined()
  h.arrive(message(11, { flags: [] }), true)
  h.arrive(message(12, { flags: [] }), true)
  expect(h.firstUnread.value).toBe(11)
  h.flag('all', 'read', true)
  h.arrive(message(13, { flags: [] }), false)
  expect(h.firstUnread.value).toBe(11)
})

it('shows names, days and topics where they change', () => {
  const noon = new Date(2026, 0, 5, 12).getTime() / 1000
  const rows = rowsOf([
    message(1, { timestamp: noon }),
    message(2, { timestamp: noon + 60 }),
    message(3, { timestamp: noon + 599 }),
    message(4, { timestamp: noon + 600 }),
    message(5, { timestamp: noon + 601, sender_id: 2 }),
    message(6, { timestamp: noon + 602, sender_id: 2, subject: 'PLAN' }),
    message(7, { timestamp: noon + 603, sender_id: 2, subject: 'Other' }),
    message(8, { timestamp: noon + 604, sender_id: 2, subject: 'Other' }),
    message(9, { timestamp: noon + 86400, sender_id: 2, subject: 'Other' }),
  ], 1, 8)
  const what = (r: (typeof rows)[number]) => (['day', 'place', 'line', 'sender'] as const).filter((k) => r[k]).join(' ')
  expect(rows.map(what)).toEqual(['day place sender', '', '', 'sender', 'sender', '', 'place sender', 'line sender', 'day sender'])
})

it('adds and removes a reaction once, also while messages load', async () => {
  const s = server(20)
  const h = useHistory(s.load)
  const tada = { user_id: 2, emoji_name: 'tada', emoji_code: '1f389', reaction_type: 'unicode_emoji' }
  let go = () => {}
  s.state.hold = new Promise((resolve) => (go = resolve))
  const opening = h.open('newest')
  h.react(5, tada, true)
  go()
  await opening
  const its = () => h.messages.value.find((m) => m.id === 5)!.reactions
  expect(its()).toEqual([tada])
  h.react(5, tada, true)
  h.react(5, { ...tada, user_id: 3 }, true)
  expect(byEmoji(its()!)).toEqual([{ first: tada, people: [2, 3] }])
  h.react(5, { ...tada, emoji_name: 'party' }, false)
  h.react(5, tada, false)
  expect(its()!.map((r) => r.user_id)).toEqual([3])
})

it('changes and removes messages, also while they load', async () => {
  const { load, state } = server(5, 3)
  const h = useHistory(load)
  await h.open('first_unread')
  h.edit(2, '<p>new</p>', ['read'], 9)
  expect(h.messages.value[1]).toMatchObject({ content: '<p>new</p>', last_edit_timestamp: 9 })
  h.remove(new Set([4]))
  expect(ids(h)).toEqual([1, 2, 3, 5])
  expect(h.firstUnread.value).toBe(5)

  let go = () => {}
  state.hold = new Promise((resolve) => (go = resolve))
  const loading = h.open('newest')
  h.arrive(message(6), false)
  h.arrive(message(7), false)
  h.edit(3, '<p>later</p>', ['read'], 10)
  h.edit(7, '<p>seven</p>', [], 11)
  h.remove(new Set([1, 6]))
  go()
  await loading
  expect(ids(h)).toEqual([2, 3, 4, 5, 7])
  expect([h.messages.value[1]!.content, h.messages.value[4]!.content]).toEqual(['<p>later</p>', '<p>seven</p>'])
})

it('moves the line to a message that is unread, if its own is deleted', async () => {
  const h = useHistory(server(6, 2).load)
  await h.open('first_unread')
  h.flag(new Set([4]), 'read', true)
  h.remove(new Set([3]))
  expect(h.firstUnread.value).toBe(5)
  h.flag('all', 'read', true)
  h.remove(new Set([5]))
  expect(h.firstUnread.value).toBeUndefined()
})

it('replays moves during a load without losing text, flags or prior edits', async () => {
  const s = server(3)
  s.all[0]!.content = 'Keep'
  const h = useHistory(s.load)
  const loading = h.open('newest')
  h.move(new Set([1, 2]), 4, 'Maps', 'Route', 50)
  h.edit(2, 'Changed', [], 50)
  h.remove(new Set([3]))
  await loading
  expect(ids(h)).toEqual([1, 2])
  expect(h.messages.value[0]).toMatchObject({ content: 'Keep', flags: ['read'], stream_id: 4, subject: 'Route', display_recipient: 'Maps', last_moved_timestamp: 50 })
  h.move(new Set([2]), 4, 'Maps', '✔ Route', undefined)
  expect(h.messages.value[1]).toMatchObject({ content: 'Changed', last_edit_timestamp: 50, last_moved_timestamp: 50 })
})
