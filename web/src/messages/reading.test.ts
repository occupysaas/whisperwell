import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useReading } from './reading'

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

it('sends what was read together, and again after a failure', async () => {
  const sent: number[][] = []
  let fail = true
  const reading = useReading(async (ids) => {
    sent.push(ids)
    if (fail) throw new Error('lost')
  })
  reading.read([1, 2])
  reading.read([2, 3])
  await vi.advanceTimersByTimeAsync(1000)
  expect(sent).toEqual([[1, 2, 3]])
  fail = false
  reading.read([4])
  await vi.advanceTimersByTimeAsync(10_000)
  expect(sent.slice(1).flat().sort()).toEqual([1, 2, 3, 4])
  await vi.advanceTimersByTimeAsync(60_000)
  expect(sent).toHaveLength(2)
})

it('sends at once when the page goes away, and nothing twice', async () => {
  const sent: number[][] = []
  const reading = useReading(async (ids) => void sent.push(ids))
  reading.read([1])
  await reading.flush()
  await reading.flush()
  await vi.advanceTimersByTimeAsync(5000)
  expect(sent).toEqual([[1]])
})

it('stops trying when the view closes', async () => {
  let tries = 0
  const reading = useReading(async () => {
    tries++
    throw new Error('lost')
  })
  reading.read([1])
  reading.stop()
  await vi.advanceTimersByTimeAsync(60_000)
  expect(tries).toBe(1)
})

it('sends the rest when the view closes, also while something is on its way', async () => {
  const sent: number[][] = []
  const reading = useReading((ids) => {
    sent.push(ids)
    return new Promise(() => {})
  })
  reading.read([1])
  await vi.advanceTimersByTimeAsync(1000)
  reading.read([2])
  reading.stop()
  expect(sent).toEqual([[1], [2]])
})
