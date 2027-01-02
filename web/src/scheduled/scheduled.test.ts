import { expect, it } from 'vitest'
import { fieldsOf, secondsOf, usualTimes } from './scheduled'

const shown = (now: string) => usualTimes(new Date(now)).map((at) => Object.values(fieldsOf(at)).join(' '))

it('offers times that are still to come, each once', () => {
  expect(shown('2027-01-01T10:00')).toEqual(['2027-01-01 18:00', '2027-01-02 09:00', '2027-01-04 09:00']) // a Friday
  expect(shown('2027-01-01T17:00')).toEqual(['2027-01-02 09:00', '2027-01-04 09:00'])
  expect(shown('2027-01-03T20:00')).toEqual(['2027-01-04 09:00']) // a Sunday
  expect(shown('2027-01-04T08:00')).toEqual(['2027-01-04 18:00', '2027-01-05 09:00', '2027-01-11 09:00']) // a Monday
  expect(shown('2026-12-31T20:00')).toEqual(['2027-01-01 09:00', '2027-01-04 09:00'])
})

it('reads the fields back', () => {
  const at = new Date(2027, 2, 5, 7, 8).getTime() / 1000
  const { date, time } = fieldsOf(at)
  expect([date, time]).toEqual(['2027-03-05', '07:08'])
  expect(secondsOf(date, time)).toBe(at)
  expect(secondsOf('', '07:08')).toBeUndefined()
  expect(secondsOf('2027-03-05', '')).toBeUndefined()
})
