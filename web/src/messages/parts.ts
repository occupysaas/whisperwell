import type { Schemas } from '../api/client'

export interface Option { text: string; hint?: string; value: string; group?: string; url?: string }
/** Something to click or choose in a message from a program for Slack. `kind` is Slack's name for it. */
export interface Field { name: string; hint?: string; optional?: boolean; tells?: boolean; lines?: boolean; decimal?: boolean; shortest?: number; longest?: number; least?: number; greatest?: number }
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
  /** Only in forms: what the form says about it. */
  field?: Field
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
  return { block: c.block, action: c.action, values, state, window: windowKey }
}

/** Forms that programs open after a click here come to this window, and not to others. */
export const windowKey = Math.random().toString(36).slice(2) + Date.now().toString(36)

/** What to start from in a new version of a form: what someone entered stays. */
export function carryOver(before: Chosen, entered: Chosen, next: readonly Part[]) {
  const all = startOf(next)
  for (const c of next.flatMap((p) => p.controls ?? [])) {
    const key = keyOf(c)
    if (!(key in all) || !(key in entered) || String(entered[key]) === String(before[key] ?? [])) continue
    // A program can take choices away.
    const mine = entered[key]!.filter((v) => !c.options || c.kind.endsWith('external_select') || c.options.some((o) => o.value === v))
    if (mine.length || !entered[key]!.length) all[key] = mine
  }
  return all
}

/** The fields of a form that have to be filled in and aren't, by block. */
export function missing(parts: readonly Part[], chosen: Chosen) {
  return parts.flatMap((p) => p.controls ?? []).filter((c) => c.field && !c.field.optional && !chosen[keyOf(c)]?.[0]?.trim()).map((c) => c.block)
}
