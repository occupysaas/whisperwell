import { others, type View } from '../messages/addresses'

export interface Draft {
  text: string
  /** For the view of a whole channel. */
  topic?: string
  /** The topic of the place, with its capitals. */
  name?: string
  at: number
  /** On the server, and the change that the server has: its `at`. */
  id?: number
  saved?: number
}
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

export const saveDraft = (person: number, place: string, draft: Draft | undefined) => saveDrafts(person, { [place]: draft })

/** Changes only these places, as another tab may write in the others. The newest text counts. */
export function saveDrafts(person: number, drafts: Record<string, Draft | undefined>) {
  if (gone.has(person)) return
  const all = readDrafts(person)
  for (const [place, draft] of Object.entries(drafts)) {
    const before = all[place]
    // What the server has is older only if someone else put back an older text.
    if (draft && before && before.at > draft.at && !(draft.at === draft.saved && before.at === before.saved)) continue
    // An empty one that has an id is still to be deleted on the server.
    if (draft?.text || draft?.topic || (draft?.id && draft.at !== draft.saved)) all[place] = draft
    else delete all[place]
  }
  try {
    localStorage.setItem(storageKey(person), JSON.stringify(all))
  } catch {
    // The text is still in the box.
  }
}

let last: (() => Promise<unknown>) | undefined
/** What to do before someone signs out. */
export const beforeLeaving = (work: () => Promise<unknown>) => (last = work)
/** Sends the last changes to the server. Nobody waits long for that. */
export const sendLast = () => Promise.race([last?.(), new Promise((resolve) => setTimeout(resolve, 3000))])

/** Someone else may use this browser next. */
export function forgetDrafts(person: number) {
  gone.add(person)
  try {
    localStorage.removeItem(storageKey(person))
  } catch {
    // Then nothing was saved either.
  }
}
