import { expect, it } from 'vitest'
import { daysName, daysWith, deletesMore, limitName, limitsWith } from './limits'

it('names a time limit in the largest unit that fits', () => {
  expect([120, 5400, 3600, 172_800, 604_800, 45].map((s) => limitName(s, 'en'))).toEqual(['2 minutes', '90 minutes', '1 hour', '2 days', '1 week', '45 seconds'])
})

it('keeps a limit that a program has set', () => {
  expect(limitsWith(900)).toEqual([120, 600, 900, 3600, 86_400, 604_800])
  expect(limitsWith(null)).toEqual(limitsWith(600))
})

it('names days, and years as years', () => {
  expect([7, 30, 365, 1095, 400].map((d) => daysName(d, 'en'))).toEqual(['7 days', '30 days', '1 year', '3 years', '400 days'])
  expect(daysWith(45).slice(0, 4)).toEqual([7, 30, 45, 90])
  expect(daysWith(-1)).toEqual(daysWith(null))
})

it('knows what deletes more', () => {
  expect([[30, -1], [30, 90], [90, 30], [-1, 30], [-1, -1], [30, 30]].map(([days, before]) => deletesMore(days!, before!))).toEqual([true, true, false, false, false, false])
})
