import { expect, test } from 'vitest'
import { carryOver, clickOf, missing, startOf, windowKey, type Part } from './parts'

test('a click says what is chosen in the other lists', () => {
  const button = { kind: 'button', block: 'b', action: 'yes' }
  const list = { kind: 'static_select', block: 'b', action: 'where', chosen: ['t'] }
  const parts: Part[] = [{ html: '<p>x</p>' }, { controls: [button, list, { kind: 'datepicker', block: 'c', action: 'day' }] }]
  const chosen = startOf(parts)
  expect(clickOf(button, [], chosen)).toEqual({ block: 'b', action: 'yes', values: [], state: [{ block: 'b', action: 'where', values: ['t'] }, { block: 'c', action: 'day', values: [] }], window: windowKey })
  expect(clickOf(list, ['l'], chosen).state).toEqual([{ block: 'c', action: 'day', values: [] }])
  chosen['["b","where"]']!.push('x')
  expect(list.chosen).toEqual(['t'])
})

test('a new version of a form keeps what someone entered', () => {
  expect(carryOver({ a: ['1'], b: [] }, { a: ['1'], b: ['mine'], gone: ['x'] }, { a: ['2'], b: [], c: ['new'] })).toEqual({ a: ['2'], b: ['mine'], c: ['new'] })
})

test('fields that are needed', () => {
  const field = (block: string, optional = false) => ({ kind: 'plain_text_input', block, action: 't', field: { name: block, optional } })
  const parts: Part[] = [{ controls: [field('a')] }, { controls: [field('b')] }, { controls: [field('c', true)] }, { controls: [{ kind: 'datepicker', block: 'd', action: 't' }] }]
  expect(missing(parts, { '["a","t"]': [' '], '["b","t"]': ['x'], '["c","t"]': [] })).toEqual(['a'])
})
