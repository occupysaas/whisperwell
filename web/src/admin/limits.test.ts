import { expect, it } from 'vitest'
import { limitName, limitsWith } from './limits'

it('names a time limit in the largest unit that fits', () => {
  expect([120, 5400, 3600, 172_800, 604_800, 45].map((s) => limitName(s, 'en'))).toEqual(['2 minutes', '90 minutes', '1 hour', '2 days', '1 week', '45 seconds'])
})

it('keeps a limit that a program has set', () => {
  expect(limitsWith(900)).toEqual([120, 600, 900, 3600, 86_400, 604_800])
  expect(limitsWith(null)).toEqual(limitsWith(600))
})
