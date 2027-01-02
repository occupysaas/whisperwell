import { expect, test } from 'vitest'
import { carryOver, clickOf, keyOf, missing, startOf, windowKey, type Part } from './parts'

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
  const one = (action: string, chosen: string[], options?: string[]) => ({ kind: options ? 'static_select' : 'plain_text_input', block: 'x', action, chosen, options: options?.map((value) => ({ value, text: value })) })
  const key = (action: string) => keyOf({ block: 'x', action })
  const next: Part[] = [{ controls: [one('a', ['2']), one('b', []), one('c', ['new']), one('city', [], ['Paris', 'Rome'])] }]
  expect(carryOver({ [key('a')]: ['1'], [key('b')]: [] }, { [key('a')]: ['1'], [key('b')]: ['mine'], [key('city')]: ['London'], gone: ['x'] }, next))
    .toEqual({ [key('a')]: ['2'], [key('b')]: ['mine'], [key('c')]: ['new'], [key('city')]: [] })
})

test('fields that are needed', () => {
  const field = (block: string, optional = false) => ({ kind: 'plain_text_input', block, action: 't', field: { name: block, optional } })
  const parts: Part[] = [{ controls: [field('a')] }, { controls: [field('b')] }, { controls: [field('c', true)] }, { controls: [{ kind: 'datepicker', block: 'd', action: 't' }] }]
  expect(missing(parts, { '["a","t"]': [' '], '["b","t"]': ['x'], '["c","t"]': [] })).toEqual(['a'])
})
