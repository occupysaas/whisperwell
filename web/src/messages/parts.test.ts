import { expect, test } from 'vitest'
import { clickOf, startOf, type Part } from './parts'

test('a click says what is chosen in the other lists', () => {
  const button = { kind: 'button', block: 'b', action: 'yes' }
  const list = { kind: 'static_select', block: 'b', action: 'where', chosen: ['t'] }
  const parts: Part[] = [{ html: '<p>x</p>' }, { controls: [button, list, { kind: 'datepicker', block: 'c', action: 'day' }] }]
  const chosen = startOf(parts)
  expect(clickOf(button, [], chosen)).toEqual({ block: 'b', action: 'yes', values: [], state: [{ block: 'b', action: 'where', values: ['t'] }, { block: 'c', action: 'day', values: [] }] })
  expect(clickOf(list, ['l'], chosen).state).toEqual([{ block: 'c', action: 'day', values: [] }])
  chosen['["b","where"]']!.push('x')
  expect(list.chosen).toEqual(['t'])
})
