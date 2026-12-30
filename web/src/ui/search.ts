import type { InjectionKey, Ref } from 'vue'

export type Choice = { value: string; label: string; disabled?: boolean; name?: string }
export type Search = (text: string, signal: AbortSignal) => Promise<{ options: Choice[]; more?: boolean }>

// Dialogs can stay mounted after closing. Discard unfinished searches on close.
export const dialogSearch: InjectionKey<{ open: Ref<boolean>; pending: Set<string> }> = Symbol('dialogSearch')

/** For a button that saves without sending a form: whether text in `root` was
 * typed but nothing chosen. The field says so and gets the focus. */
export function unchosen(root: string | HTMLElement | null) {
  const box = (typeof root === 'string' ? document.querySelector(root) : root)?.querySelector<HTMLElement>('[data-unchosen]')
  box?.focus()
  return !!box
}
