import { nextTick } from 'vue'

// For a moment, the browser leaves the focus on a button in a dialog that closed.
const lost = () => {
  const at = document.activeElement
  return !at || at === document.body || !at.checkVisibility()
}

/** Moves the focus on when what had it is gone. */
export async function catchFocus(target: () => HTMLElement | null | undefined) {
  // By the next frame, a dialog that was closing has given its focus back.
  await new Promise(requestAnimationFrame)
  if (lost()) target()?.focus()
}

/** After a refused form: goes to its first field with an error, and opens the
 * tab that it's in. */
export async function focusError(form: string | HTMLElement | null) {
  await nextTick()
  const root = typeof form === 'string' ? document.querySelector(form) : form
  const field = root?.querySelector<HTMLElement>('[aria-invalid=true]')
  for (let panel = field?.closest('[role=tabpanel]'); panel; panel = panel.parentElement?.closest('[role=tabpanel]')) {
    if (panel.checkVisibility()) break
    document.getElementById(panel.getAttribute('aria-labelledby')!)?.click()
    await nextTick()
  }
  field?.focus()
}
