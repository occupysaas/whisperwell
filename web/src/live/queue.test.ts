import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { follow, pause, type LiveEvent, type Server } from './queue'

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

const event = (id: number): LiveEvent => ({ id, type: 'test' })
const gone = new Error('gone')
const over = new Error('over')

/** Follows a server that gives these answers in turn, and then nothing more. */
async function run(registers: (number | Error)[], answers: (LiveEvent[] | Error)[], time = 600_000) {
  const log: string[] = []
  const stop = new AbortController()
  const silent = () => new Promise<never>(() => {})
  let queues = 0
  const server: Server<string> = {
    register: () => {
      const next = registers.shift()
      if (next === undefined) return silent()
      if (next instanceof Error) return Promise.reject(next)
      return Promise.resolve({ queue: `q${++queues}`, last: next, state: `state ${queues}` })
    },
    events: (queue, last, wait) => {
      log.push(`${queue} after ${last}${wait ? '' : ' at once'}`)
      const next = answers.shift()
      return next === undefined ? silent() : next instanceof Error ? Promise.reject(next) : Promise.resolve(next)
    },
  }
  void follow(server, {
    started: (state) => log.push(state),
    event: (e) => {
      log.push(`event ${e.id}`)
      if (e.id === 13) throw new Error('unlucky')
    },
    connected: (yes) => log.push(yes ? 'connected' : 'no connection'),
    judge: (error) => (error === gone ? 'gone' : error === over ? 'over' : 'again'),
  }, stop.signal)
  await vi.advanceTimersByTimeAsync(time)
  stop.abort()
  return log
}

it('gives each event once and in order, and goes on after one that fails', async () => {
  const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
  expect(await run([5], [[event(6), event(13)], [event(13), event(14)], []]))
    .toEqual(['state 1', 'q1 after 5', 'event 6', 'event 13', 'q1 after 13', 'event 14', 'q1 after 14', 'q1 after 14'])
  expect(errors).toHaveBeenCalledOnce()
})

it('starts again when the queue is gone', async () => {
  expect(await run([1, 9], [gone, [event(10)]])).toEqual(['state 1', 'q1 after 1', 'state 2', 'q2 after 9 at once', 'event 10', 'q2 after 10'])
})

it('says that there is no connection after the second failure', async () => {
  const lost = new Error('lost')
  expect(await run([1], [lost, [event(2)]])).toEqual(['state 1', 'q1 after 1', 'q1 after 1 at once', 'event 2', 'q1 after 2'])
  expect(await run([1], [lost, lost, []])).toEqual(['state 1', 'q1 after 1', 'q1 after 1 at once', 'no connection', 'q1 after 1 at once', 'connected', 'q1 after 1'])
})

it('notices when the network goes away while it waits', async () => {
  const log: string[] = []
  const stop = new AbortController()
  let asked = 0
  void follow({
    register: () => Promise.resolve({ queue: 'q', last: 1, state: '' }),
    events: (_queue, _last, _wait, signal) => new Promise((_, reject) => {
      asked++
      if (asked === 2) reject(new Error('lost'))
      signal.addEventListener('abort', () => reject(signal.reason as Error))
    }),
  }, { started: () => {}, event: () => {}, connected: (yes) => log.push(yes ? 'connected' : 'no connection'), judge: () => 'again' }, stop.signal)
  await vi.advanceTimersByTimeAsync(10)
  dispatchEvent(new Event('offline'))
  await vi.advanceTimersByTimeAsync(1100)
  expect([asked, log]).toEqual([2, ['no connection']])
  stop.abort()
})

it('waits between queues that are refused at once', async () => {
  const log = await run(Array(1000).fill(1), Array(1000).fill(gone), 60_000)
  expect(log.filter((line) => line.startsWith('state')).length).toBeLessThan(12)
})

it('ends with the session', async () => {
  expect(await run([1, 2], [over])).toEqual(['state 1', 'q1 after 1'])
})

it('waits longer each time, up to a minute', () => {
  expect([1, 2, 3, 20].map((n) => pause(n, 1))).toEqual([1000, 2000, 4000, 60_000])
  expect(pause(20, 0)).toBe(30_000)
})
