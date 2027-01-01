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

it('says one thing after another, and again after a failure', async () => {
  const said: string[] = []
  const answers: { ok: () => void; no: (why: Error) => void }[] = []
  const typing = tellTyping<string>(() => usualTimes, (op, where) => {
    said.push(`${op} ${where}`)
    return new Promise<void>((ok, no) => answers.push({ ok, no }))
  })
  typing.key('a', 'A')
  typing.stop()
  expect(said).toEqual(['start A'])
  answers[0]!.ok()
  await vi.advanceTimersByTimeAsync(0)
  expect(said.splice(0)).toEqual(['start A', 'stop A'])
  answers[1]!.ok()
  await vi.advanceTimersByTimeAsync(0)
  typing.key('a', 'A')
  answers[2]!.no(new Error('no connection'))
  await vi.advanceTimersByTimeAsync(0)
  typing.key('a', 'A')
  expect(said).toEqual(['start A', 'start A'])
})

it('says it once in a while, and when it is over', async () => {
  const said: string[] = []
  const typing = tellTyping<string>(() => usualTimes, async (op, where) => said.push(`${op} ${where}`))
  typing.key('a', 'A')
  for (let i = 0; i < 3; i++) {
    await vi.advanceTimersByTimeAsync(10_000)
    typing.key('a', 'A')
  }
  expect(said.splice(0)).toEqual(['start A', 'start A'])
  typing.key('b', 'B')
  await vi.advanceTimersByTimeAsync(0)
  expect(said.splice(0)).toEqual(['stop A', 'start B'])
  await vi.advanceTimersByTimeAsync(12_000)
  expect(said.splice(0)).toEqual(['stop B'])
  typing.stop()
  expect(said).toEqual([])
})
