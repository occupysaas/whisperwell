import { expect, it } from 'vitest'
import { UnreadMessages } from '../live/unread'
import type { View } from '../messages/addresses'
import { find } from './find'
import { afterOpen } from './inbox'
import { shownTopics } from './topics'

it('counts as a plain list does', () => {
  // Not random, so that a failure can be repeated.
  let seed = 7
  const chance = (n: number) => (seed = (seed * 48271) % 2147483647) % n
  const views: View[] = [
    { kind: 'channel', channel: 1, topic: 'Plan' }, { kind: 'channel', channel: 1, topic: 'PLAN' }, { kind: 'channel', channel: 1, topic: '' },
    { kind: 'channel', channel: 11, topic: 'Plan' }, { kind: 'direct', people: [1] }, { kind: 'direct', people: [1, 11] },
  ]
  const place = (v: View) => (v.kind === 'direct' ? `d${v.people}` : `c${v.channel} ${v.topic!.toLowerCase()}`)
  const unread = new UnreadMessages()
  let list: { id: number; view: View }[] = []
  for (let i = 0; i < 5000; i++) {
    const what = chance(100)
    if (what < 60) {
      const id = 1 + chance(3000)
      const view = views[chance(views.length)]!
      unread.add(id, view)
      if (!list.some((m) => m.id === id)) list.push({ id, view })
    } else if (what < 98) {
      const ids = Array.from({ length: chance(5) }, () => 1 + chance(3000))
      unread.remove(ids)
      list = list.filter((m) => !ids.includes(m.id))
    } else if (what < 99) {
      unread.leave(1)
      list = list.filter((m) => m.view.kind === 'direct' || m.view.channel !== 1)
    } else if (chance(4) === 0) {
      unread.clear()
      list = []
    }
    expect(unread.size).toBe(list.length)
    if (i % 25) continue
    const plain = new Map<string, number[]>()
    for (const m of list) plain.set(place(m.view), [...plain.get(place(m.view)) ?? [], m.id])
    const sorted = (all: Iterable<[string, number, number]>) => [...all].sort((a, b) => a[0].localeCompare(b[0]))
    expect(sorted([...unread.places.values()].map((p) => [p.key, p.ids.size, p.newest])))
      .toEqual(sorted([...plain].map(([key, ids]) => [key, ids.length, Math.max(...ids)])))
  }
})

it('shows the newest topics, older ones with unread messages, and the open one', () => {
  const topics = Array.from({ length: 20 }, (_, i) => ({ name: `t${i}`, unread: i >= 8 ? 1 : 0, muted: i === 1 || i === 15 }))
  const names = (open?: string) => shownTopics(topics, (t) => t.unread, open).map((t) => t.name)
  expect(names()).toEqual(['t0', 't2', 't3', 't4', 't5', 't6', 't8', 't9', 't10', 't11'])
  expect(names('T15')).toEqual(['t0', 't2', 't3', 't4', 't5', 't6', 't8', 't9', 't10', 't11', 't15'])
  expect(names('t1').slice(0, 3)).toEqual(['t0', 't1', 't2'])
})

it('finds by the beginnings of words', () => {
  const all = ['Design team', 'Team lunch', 'Équipe', 'Mei Tanaka', 'שלום לכולם', '設計チーム', 'release-0.1', 'Steam'].map((name, i) => ({ key: name, name, last: i }))
  const names = (text: string) => find(all, text).map((f) => f.name)
  expect(names('team')).toEqual(['Team lunch', 'Design team'])
  expect(names('te de')).toEqual(['Design team'])
  expect(names('equ')).toEqual(['Équipe'])
  expect(names('TANAKA me')).toEqual(['Mei Tanaka'])
  expect(names('לכ')).toEqual(['שלום לכולם'])
  expect(names('チーム')).toEqual(['設計チーム'])
  expect(names('0')).toEqual(['release-0.1'])
  expect(names('?')).toEqual([])
  expect(names('')).toHaveLength(all.length)
  expect(names('')[0]).toBe('Steam')
})

it('goes to what is unread after the open conversation', () => {
  const topic = (channel: number, name: string) => ({ key: `c${channel} ${name}`, view: { kind: 'channel', channel, topic: name } as View, ids: new Set([1]), newest: 1 })
  const all = [topic(7, 'a'), topic(3, 'b'), topic(3, 'c'), topic(5, 'd')]
  const channels = [7, 3, 4, 5]
  const next = (channel?: number, name?: string, list = all) => afterOpen(list, channel === undefined ? undefined : { kind: 'channel', channel, ...(name !== undefined && { topic: name }) }, channels)?.key
  expect(next()).toBe('c7 a')
  expect(next(3, 'B')).toBe('c3 c')
  expect(next(5, 'd')).toBe('c7 a')
  expect(next(3, 'read')).toBe('c3 b') // read meanwhile: first the rest of its channel
  expect(next(4, 'read')).toBe('c5 d')
  expect(next(3)).toBe('c3 b') // a whole channel
  expect(next(5, 'read', all.slice(0, 3))).toBe('c7 a')
  expect(next(7, 'a', all.slice(0, 1))).toBeUndefined()
  const direct = (id: number) => ({ key: `d${id}`, view: { kind: 'direct', people: [id] } as View, ids: new Set([1]), newest: 1 })
  expect(afterOpen([direct(1), direct(2)], { kind: 'direct', people: [1] }, channels)?.key).toBe('d2')
  expect(afterOpen([direct(1)], { kind: 'channel', channel: 9 }, channels)?.key).toBe('d1')
})
