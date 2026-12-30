import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { addressOf, belongs, fromZulip, narrowOf, viewAt, type View } from './addresses'
import type { Message } from './message'

const page = { template: '' }
const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/channel/:channel', component: page }, { path: '/direct/:people', component: page }] })
const at = (address: string) => {
  const { params, query } = router.resolve(address)
  return viewAt(params, query)
}

it.each<[View, number | undefined, string]>([
  [{ kind: 'channel', channel: 12 }, undefined, '/channel/12-the-lobby'],
  [{ kind: 'channel', channel: 12, topic: 'Plan' }, undefined, '/channel/12-the-lobby?topic=Plan'],
  [{ kind: 'channel', channel: 12, topic: '' }, 7, '/channel/12-the-lobby?topic=&near=7'],
  [{ kind: 'direct', people: [3, 5] }, 7, '/direct/3,5?near=7'],
])('%j has an address and is found there', (view, near, address) => {
  expect(addressOf(view, { near, name: 'the lobby' })).toBe(address)
  expect(at(address)).toEqual({ view, near })
})

it.each(['.', '..', 'a/b', 'near', '100% & more?', '#1', 'שלום', ' a+b '])('keeps the topic %j', (topic) => {
  expect(at(addressOf({ kind: 'channel', channel: 1, topic }, { name: 'a/b ?#' }))?.view).toEqual({ kind: 'channel', channel: 1, topic })
})

it.each(['/channel/lobby', '/channel/12x', '/direct/3,', '/direct/Mei'])('finds nothing at %s', (address) => expect(at(address)).toBeUndefined())

it.each([
  ['#narrow/channel/12-lobby', '/channel/12'],
  ['#narrow/stream/12/subject/Plan.20B.2E/near/7', '/channel/12?topic=Plan+B.&near=7'],
  ['#narrow/channel/12-lobby/topic/Plan/with/7', '/channel/12?topic=Plan'],
  ['#narrow/channel/12/topic/', '/channel/12?topic='],
  ['#narrow/dm/5,3-group/near/7', '/direct/3,5?near=7'],
  ['#narrow/pm-with/3-Mei-Tanaka', '/direct/3'],
  ['#narrow/is/starred', undefined],
  ['#narrow/-channel/12', undefined],
  ['#narrow/channel/12/topic/.zz', undefined],
  ['#settings', undefined],
  ['', undefined],
])('reads %s of Zulip', (hash, address) => expect(fromZulip(hash)).toBe(address))

describe('a message', () => {
  const inTopic = { stream_id: 12, subject: 'Plan', display_recipient: 'lobby' } as Message
  const direct = (...ids: number[]) => ({ display_recipient: ids.map((id) => ({ id, full_name: '' })) }) as unknown as Message
  it.each<[Message, View, boolean]>([
    [inTopic, { kind: 'channel', channel: 12 }, true],
    [inTopic, { kind: 'channel', channel: 12, topic: 'PLAN' }, true],
    [inTopic, { kind: 'channel', channel: 12, topic: '' }, false],
    [inTopic, { kind: 'channel', channel: 13 }, false],
    [inTopic, { kind: 'direct', people: [12] }, false],
    [direct(1, 5, 3), { kind: 'direct', people: [3, 5] }, true],
    [direct(1, 5, 3), { kind: 'direct', people: [1, 3, 5] }, true],
    [direct(1, 5), { kind: 'direct', people: [3, 5] }, false],
    [direct(1), { kind: 'direct', people: [1] }, true],
  ])('%j in %j: %s', (message, view, expected) => expect(belongs(message, view, 1)).toBe(expected))
  it('is asked for by filters', () => {
    expect(narrowOf({ kind: 'direct', people: [1, 3] }, 1)).toEqual([{ operator: 'dm', operand: [3] }])
    expect(narrowOf({ kind: 'channel', channel: 2, topic: '' }, 1)).toEqual([{ operator: 'channel', operand: 2 }, { operator: 'topic', operand: '' }])
  })
})
