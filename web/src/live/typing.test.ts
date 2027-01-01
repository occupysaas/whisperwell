import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { tellTyping, usualTimes, useTypists } from './typing'

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

it('knows who is writing, until they stop or nothing comes any more', () => {
  const all = useTypists(() => usualTimes)
  all.start('c1 plan', 7)
  all.start('c1 tea', 8)
  all.start('c1 tea', 7)
  all.start('c12 tea', 9)
  all.start('d7', 7)
  expect([all.at('c1 plan'), all.at('c1'), all.at('c12'), all.at('d7')]).toEqual([[7], [7, 8], [9], [7]])
  all.stop('c1 plan', 7)
  expect(all.at('c1 plan')).toEqual([])
  vi.advanceTimersByTime(40_000)
  all.start('c1 tea', 8)
  vi.advanceTimersByTime(10_000)
  expect(all.at('c1')).toEqual([8])
  all.clear()
  expect(all.at('c1')).toEqual([])
})

it('says it once in a while, and when it is over', () => {
  const said: string[] = []
  const typing = tellTyping<string>(() => usualTimes, (op, where) => said.push(`${op} ${where}`))
  typing.key('a', 'A')
  for (let i = 0; i < 3; i++) {
    vi.advanceTimersByTime(10_000)
    typing.key('a', 'A')
  }
  expect(said.splice(0)).toEqual(['start A', 'start A'])
  typing.key('b', 'B')
  expect(said.splice(0)).toEqual(['stop A', 'start B'])
  vi.advanceTimersByTime(12_000)
  expect(said.splice(0)).toEqual(['stop B'])
  typing.stop()
  expect(said).toEqual([])
})
