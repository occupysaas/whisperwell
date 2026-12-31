import { zulip } from '../api/zulip'

/** When people were last active, in seconds, and what time it is for the server. Without
 * anything, nobody says any more who is here. */
export type Seen = (active?: Map<number, number>, now?: number) => void

/** Reports that this person is here, and hears about others. */
export function reportPresence(signal: AbortSignal, heard: Seen) {
  let timer: number | undefined
  let since = -1 // the last change that this page knows
  let ahead = 0 // the server's clock, compared with this one, in seconds
  let turn = 0 // answers to earlier settings don't count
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
    const mine = ++turn
    if (signal.aborted) return
    if (!allowed || !enabled) {
      since = -1
      heard()
      return
    }
    async function ping() {
      const active = !document.hidden && Date.now() - lastInput < seconds * 1000
      try {
        const answer = await zulip('post', '/users/me/presence', { signal, values: { status: active ? 'active' : 'idle', last_update_id: since } })
        if (signal.aborted || mine !== turn) return
        since = answer.presence_last_update_id ?? since
        const all = Object.entries((answer.presences ?? {}) as Record<string, { active_timestamp?: number }>)
        if (answer.server_timestamp) ahead = answer.server_timestamp - Date.now() / 1000
        heard(new Map(all.map(([id, one]) => [Number(id), one.active_timestamp ?? 0])), Date.now() / 1000 + ahead)
      } catch {
        // A missed report can wait until the next minute. Others may have left meanwhile.
        if (!signal.aborted && mine === turn) heard(new Map(), Date.now() / 1000 + ahead)
      }
    }
    void ping()
    timer = window.setInterval(() => void ping(), seconds * 1000)
  }
}
