/**
 * Saves settings one after another, in the order of the choices. The page shows a choice
 * at once. If the server refuses it, what the server had last comes back: `known` is
 * that, and live events keep it up to date.
 */
export function useSaving(send: (name: string, value: unknown) => Promise<unknown>) {
  let shown: Record<string, unknown> = {}
  let known: Record<string, unknown> = {}
  const waiting = new Map<string, number>()
  let last: Promise<unknown> = Promise.resolve()

  /** Another state from the server: a new person, or after a break. */
  function start(values: Record<string, unknown>) {
    shown = values
    known = { ...values }
    waiting.clear()
  }
  /** What the server says that it has now. A choice on its way stays on the page. */
  function heard(name: string, value: unknown) {
    known[name] = value
    if (!waiting.get(name)) shown[name] = value
  }
  /** Says whether the server took it. */
  function save(name: string, value: unknown): Promise<boolean> {
    const mine = shown
    mine[name] = value
    waiting.set(name, (waiting.get(name) ?? 0) + 1)
    const done = last.then(async () => {
      if (mine !== shown) return true // someone else, or another state
      let ok = true
      try {
        await send(name, value)
        if (mine === shown) known[name] = value
      } catch {
        ok = false
      }
      if (mine !== shown) return true
      const left = waiting.get(name)! - 1
      waiting.set(name, left)
      if (!left) shown[name] = known[name]
      return ok
    })
    last = done
    return done
  }
  return { start, heard, save }
}
