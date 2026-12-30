// Adapted from Zulip: web/src/server_events.js, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: a lost queue doesn't reload the page. It starts again and
// says so.

export interface LiveEvent { id: number; type: string; [field: string]: unknown }
export interface Server<State> {
  /** Starts a queue. Its state is everything until the queue's first event. */
  register: (signal: AbortSignal) => Promise<{ queue: string; last: number; state: State }>
  /** Waits for events after `last`, or answers at once. */
  events: (queue: string, last: number, wait: boolean, signal: AbortSignal) => Promise<LiveEvent[]>
}
export interface Listener<State> {
  started: (state: State) => void
  event: (event: LiveEvent) => void
  connected: (yes: boolean) => void
  /** What to do about an error: the queue is gone, the session is over, or try again. */
  judge: (error: unknown) => 'gone' | 'over' | 'again'
}

/** How long to wait after so many failures: longer each time, and not all at once. */
export const pause = (failures: number, chance = Math.random()) => Math.min(60_000, 1000 * 2 ** (failures - 1)) * (0.5 + chance / 2)

/** The server answers within 50 s, with nothing if nothing happened. */
const patience = 90_000

/** Follows what happens on the server until the signal ends it. */
export async function follow<State>(server: Server<State>, listener: Listener<State>, stop: AbortSignal) {
  let queue: string | undefined
  let last = -1
  let failures = 0
  while (!stop.aborted) {
    // A computer that slept can leave a connection that never answers.
    // Neither does one whose network went away.
    const lost = new AbortController()
    const lose = () => lost.abort()
    addEventListener('offline', lose)
    const signal = AbortSignal.any([stop, lost.signal, AbortSignal.timeout(patience)])
    try {
      if (queue === undefined) {
        const begun = await server.register(signal)
        if (stop.aborted) return
        queue = begun.queue
        last = begun.last
        if (failures > 1) listener.connected(true)
        listener.started(begun.state)
      } else {
        const events = await server.events(queue, last, !failures, signal) // after a failure, first see whether it works
        if (stop.aborted) return
        for (const event of events) {
          if (event.id <= last) continue
          last = event.id
          try {
            listener.event(event)
          } catch (error) {
            console.error(`An event of the kind ${event.type} failed.`, error)
          }
        }
        if (failures > 1) listener.connected(true)
        failures = 0
      }
    } catch (error) {
      if (stop.aborted) return
      const verdict = listener.judge(error)
      if (verdict === 'over') return
      failures++
      if (verdict === 'gone' && queue !== undefined) {
        queue = undefined
        if (failures === 1) continue
      }
      if (failures > 1) listener.connected(false) // one failure is nothing
      await wait(pause(failures), stop)
    } finally {
      removeEventListener('offline', lose)
    }
  }
}

/** Ends early when the browser is online again. */
const wait = (time: number, stop: AbortSignal) => new Promise<void>((resolve) => {
  const done = () => {
    clearTimeout(timer)
    removeEventListener('online', done)
    stop.removeEventListener('abort', done)
    resolve()
  }
  const timer = setTimeout(done, time)
  addEventListener('online', done)
  stop.addEventListener('abort', done)
})
