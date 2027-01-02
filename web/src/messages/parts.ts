import type { Schemas } from '../api/client'

export interface Option { text: string; hint?: string; value: string; group?: string; url?: string }
/** Something to click or choose in a message from a program for Slack. `kind` is Slack's name for it. */
export interface Control {
  kind: string
  block: string
  action: string
  text?: string
  label?: string
  url?: string
  style?: string
  options?: Option[]
  chosen?: string[]
  most?: number
  confirm?: { title: string; text: string; yes: string; no: string; style?: string }
}
/** A piece of such a message, in order: HTML that the server made safe, or controls. */
export interface Part { html?: string; controls?: Control[] }

export type Chosen = Record<string, string[]>
export const keyOf = (c: Pick<Control, 'block' | 'action'>) => JSON.stringify([c.block, c.action])
export const severalIn = (c: Control) => c.kind.startsWith('multi_') || c.kind === 'checkboxes'

/** What is chosen from the start. */
export function startOf(parts: readonly Part[]) {
  const all: Chosen = {}
  for (const c of parts.flatMap((p) => p.controls ?? [])) if (c.kind !== 'button' && c.kind !== 'overflow') all[keyOf(c)] = [...(c.chosen ?? [])]
  return all
}

/** What the server wants to know of a click: the choice, and all others of the message. */
export function clickOf(c: Control, values: string[], chosen: Chosen): Schemas['SlackClick'] {
  const state = Object.entries(chosen).filter(([key]) => key !== keyOf(c)).map(([key, values]) => {
    const [block, action] = JSON.parse(key) as [string, string]
    return { block, action, values }
  })
  return { block: c.block, action: c.action, values, state }
}
