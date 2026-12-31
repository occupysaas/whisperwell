import { zulip } from '../api/zulip'

/** When people were last active, in seconds, and what time it is for the server. */
export type Seen = (active: Map<number, number>, now: number) => void

/** Reports that this person is here, and hears about others. */
export function reportPresence(signal: AbortSignal, heard: Seen) {
  let timer: number | undefined
  let since = -1 // the last change that this page knows
  let lastInput = Date.now()
  function input() {
    lastInput = Date.now()
  }
  // Scrolling a list and moving the focus don't reach the window otherwise.
  for (const event of ['keydown', 'pointerdown', 'pointermove', 'scroll', 'focus']) {
    window.addEventListener(event, input, { signal, passive: true, capture: true })
  }
  signal.addEventListener('abort', () => window.clearInterval(timer))
  return (allowed: boolean, enabled: boolean, seconds: number) => {
    window.clearInterval(timer)
    if (!allowed || !enabled || signal.aborted) return
    async function ping() {
      const active = !document.hidden && Date.now() - lastInput < seconds * 1000
      try {
        const answer = await zulip('post', '/users/me/presence', { signal, values: { status: active ? 'active' : 'idle', last_update_id: since } })
        if (signal.aborted) return
        since = answer.presence_last_update_id ?? since
        const all = Object.entries((answer.presences ?? {}) as Record<string, { active_timestamp?: number }>)
        heard(new Map(all.map(([id, one]) => [Number(id), one.active_timestamp ?? 0])), answer.server_timestamp ?? Date.now() / 1000)
      } catch {
        // A missed report can wait until the next minute.
      }
    }
    void ping()
    timer = window.setInterval(() => void ping(), seconds * 1000)
  }
}
