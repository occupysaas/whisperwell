import { expect, test } from 'vitest'
import { statusAfter } from './statuses'

const car = { emoji_name: 'car', emoji_code: '1f697', reaction_type: 'unicode_emoji' as const }
test('a status changes in parts', () => {
  const both = statusAfter(undefined, { status_text: 'at lunch', ...car })
  expect(both).toEqual({ text: 'at lunch', emoji: car })
  expect(statusAfter(both, { status_text: 'back' })).toEqual({ text: 'back', emoji: car })
  expect(statusAfter(both, { emoji_name: '', emoji_code: '' })).toEqual({ text: 'at lunch' })
  expect(statusAfter(both, {})).toEqual(both)
  expect(statusAfter({ text: 'back' }, { status_text: '' })).toBeUndefined()
  expect(statusAfter(undefined, {})).toBeUndefined()
})
