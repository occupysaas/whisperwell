import { expect, it } from 'vitest'
import { addressFor, filtersOf, isEmpty, partsOf, queryAt } from './query'

it('keeps a search in its address', () => {
  const query = { words: 'plan b', where: 'c12', from: '5', has: 'link' }
  expect(queryAt(addressFor(query).query)).toEqual(query)
  expect(addressFor({ words: ' ', where: '', from: '', has: '' }).query).toEqual({})
})

it('leaves out what it does not know', () => {
  expect(queryAt({ q: ['a', 'b'], in: 'c1x', from: 'me', has: 'poll' })).toEqual({ words: 'a', where: '', from: '', has: '' })
  expect(isEmpty(queryAt({ in: 'public' }))).toBe(true)
})

it('asks the server with its filters', () => {
  expect(filtersOf({ words: 'plan', where: 'public', from: '5', has: 'image' })).toEqual([
    { operator: 'channels', operand: 'public' }, { operator: 'sender', operand: 5 }, { operator: 'has', operand: 'image' }, { operator: 'search', operand: 'plan' },
  ])
  expect(filtersOf({ words: '', where: 'c12', from: '', has: '' })).toEqual([{ operator: 'channel', operand: 12 }])
})

it('reads what is marked in a topic as text', () => {
  expect(partsOf('A <span class="highlight">spring</span> &lt;b&gt;')).toEqual([{ text: 'A ', hit: false }, { text: 'spring', hit: true }, { text: ' <b>', hit: false }])
})
