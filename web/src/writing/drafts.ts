import { others, type View } from '../messages/addresses'

export interface Draft { text: string; /** For the view of a whole channel. */ topic?: string; at: number }
export type Drafts = Record<string, Draft>

const most = 100
const kept = 30 * 24 * 60 * 60 * 1000

/** The place of a view, whatever the capitals of its topic. */
export const placeOf = (view: View, me: number) => view.kind === 'direct'
  ? `d${others(view.people, me).join()}`
  : `c${view.channel}${view.topic === undefined ? '' : ` ${view.topic.toLowerCase()}`}`

export const storageKey = (person: number) => `whisperwell.drafts.${person}`

export function readDrafts(person: number, now = Date.now()): Drafts {
  try {
    const all = Object.entries(JSON.parse(localStorage.getItem(storageKey(person)) ?? '{}') as Drafts)
    return Object.fromEntries(all.filter(([, d]) => typeof d?.text === 'string' && d.at > now - kept).sort(([, a], [, b]) => b.at - a.at).slice(0, most))
  } catch {
    return {} // storage can be blocked, or hold something else
  }
}

const gone = new Set<number>()
/** From now on this person's drafts are kept, until they sign out. */
export const keepDrafts = (person: number) => gone.delete(person)

/** Changes only this place, as another tab may write in the others. The newest text counts. */
export function saveDraft(person: number, place: string, draft: Draft | undefined) {
  if (gone.has(person)) return
  const all = readDrafts(person)
  if (draft && (all[place]?.at ?? 0) > draft.at) return
  if (draft?.text || draft?.topic) all[place] = draft
  else delete all[place]
  try {
    localStorage.setItem(storageKey(person), JSON.stringify(all))
  } catch {
    // The text is still in the box.
  }
}

/** Someone else may use this browser next. */
export function forgetDrafts(person: number) {
  gone.add(person)
  try {
    localStorage.removeItem(storageKey(person))
  } catch {
    // Then nothing was saved either.
  }
}
