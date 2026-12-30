import { zulip } from '../api/zulip'

/** Tells the server what was read: together, once a second, and again after a failure. */
export function useReading(send = (messages: number[]) => zulip('post', '/messages/flags', { values: { messages, op: 'add', flag: 'read' } }) as Promise<unknown>) {
  let waiting = new Set<number>()
  let timer: ReturnType<typeof setTimeout> | undefined
  let sending = false
  let stopped = false

  function plan(time: number) {
    timer ??= setTimeout(flush, time)
  }
  async function flush() {
    clearTimeout(timer)
    timer = undefined
    if (sending || !waiting.size) return
    const now = waiting
    waiting = new Set()
    sending = true
    let failed = false
    try {
      await send([...now])
    } catch {
      failed = true
      waiting = new Set([...now, ...waiting])
    }
    sending = false
    if (waiting.size && !stopped) plan(failed ? 10_000 : 1000)
  }
  function read(ids: number[]) {
    ids.forEach((id) => waiting.add(id))
    if (waiting.size) plan(1000)
  }
  /** Sends the rest once. Later someone else may be signed in. */
  function stop() {
    stopped = true
    clearTimeout(timer)
    if (waiting.size) send([...waiting]).catch(() => {})
    waiting = new Set()
  }
  return { read, flush, stop }
}
