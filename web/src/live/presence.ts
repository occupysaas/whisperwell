import { zulip } from '../api/zulip'

export function reportPresence(signal: AbortSignal) {
  let timer: number | undefined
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
    function ping() {
      const active = !document.hidden && Date.now() - lastInput < seconds * 1000
      // A missed report can wait until the next minute.
      void zulip('post', '/users/me/presence', { signal, values: { status: active ? 'active' : 'idle', ping_only: true } }).catch(() => {})
    }
    ping()
    timer = window.setInterval(ping, seconds * 1000)
  }
}
