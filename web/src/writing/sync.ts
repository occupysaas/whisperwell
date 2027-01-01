import { watch, type Ref } from 'vue'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import { others } from '../messages/addresses'
import { beforeLeaving, readDrafts, saveDrafts, type Draft, type Drafts } from './drafts'
import { tidy } from './edit'

/** A draft as the server has it. */
export interface RawDraft { id: number; type: '' | 'private' | 'stream'; to: number[]; topic: string; content: string; timestamp: number }
type Place = Pick<RawDraft, 'type' | 'to' | 'topic'>

const second = (time: number) => Math.floor(time / 1000)
/** The server doesn't have the last change. */
const isNew = (d: Draft) => d.at !== d.saved

/** Where the server keeps what is written in a place. */
export function toServer(place: string, draft: Draft): Place {
  if (place[0] === 'd') return { type: 'private', to: place.slice(1).split(',').map(Number), topic: '' }
  const space = place.indexOf(' ')
  const topic = space < 0 ? draft.topic ?? '' : draft.name?.toLowerCase() === place.slice(space + 1) ? draft.name : place.slice(space + 1)
  return { type: 'stream', to: [Number(place.slice(1, space < 0 ? undefined : space))], topic: topic.trim() }
}
/** The place of what the server has. Without a topic, it's the whole channel. */
export function fromServer(raw: Place, me: number) {
  if (!raw.to.length || !raw.type) return
  return raw.type === 'private' ? `d${others(raw.to, me).join()}` : `c${raw.to[0]}${raw.topic ? ` ${raw.topic.toLowerCase()}` : ''}`
}

/** Keeps the drafts of this browser and those on the server the same. In each
 * place, the newest counts. Those of a place that is changing stay as they are. */
export function useSync(drafts: Ref<Drafts>) {
  const live = useLiveStore()
  let timer: ReturnType<typeof setTimeout> | undefined
  const waiting = new Set<string>()
  const on = () => live.ready && live.settings.enable_drafts_synchronization !== false

  function later(place: string, time = 2000) {
    waiting.add(place)
    clearTimeout(timer)
    timer = setTimeout(() => void flush(), time)
  }
  let line = Promise.resolve()
  /** Sends what waits. Other tabs wait meanwhile, so that none saves a draft twice. */
  function flush() {
    clearTimeout(timer)
    const person = live.me
    return (line = line.then(async () => {
      const work = async () => {
        for (const place of [...waiting]) if (person === live.me) await send(place, person)
      }
      // Browsers have locks only on secure pages.
      if (waiting.size) await (navigator.locks ? navigator.locks.request('whisperwell.drafts', work) : work())
    }).catch(() => {}))
  }
  async function send(place: string, person: number, leaving = false) {
    if (!on() || (!leaving && !live.connected)) return // it's sent when the server is back
    waiting.delete(place)
    const draft = drafts.value[place]
    if (!draft) return
    const stored = readDrafts(person)[place]
    if (stored?.id && !draft.id) draft.id = stored.id // another tab was first
    if (stored?.saved === draft.at) draft.saved = draft.at
    if (!isNew(draft)) return
    const { at, id, text } = draft
    const more = { keepalive: leaving, ...(!leaving && { signal: AbortSignal.timeout(20_000) }) }
    let now = id
    try {
      if (!text.trim()) {
        if (id) await zulip('delete', '/drafts/{draft_id}', { path: { draft_id: id }, ...more })
        now = undefined
      } else if (text.length <= live.limits.text) {
        const raw = { ...toServer(place, draft), content: text, timestamp: at / 1000 }
        if (id) await zulip('patch', '/drafts/{draft_id}', { path: { draft_id: id }, values: { draft: raw }, ...more })
        else now = (await zulip('post', '/drafts', { values: { drafts: [raw] }, ...more })).ids?.[0]
      } // a longer one stays in this browser until it's shorter
    } catch (error) {
      if (!(error instanceof ZulipError) || error.status >= 500 || error.status === 429) {
        if (!leaving && person === live.me) later(place, 30_000)
        return
      }
      now = undefined
      if (error.status === 404 && text.trim()) { // it was deleted elsewhere, while someone went on here
        if (person !== live.me) return
        draft.id = undefined
        store(place)
        return later(place, 0)
      }
      // Refused: this browser still has it.
    }
    if (person !== live.me) return
    const after = drafts.value[place]
    if (!after) return
    after.id = now
    if (after.at === at) after.saved = at
    store(place)
  }
  const store = (...places: string[]) => saveDrafts(live.me, Object.fromEntries(places.map((place) => [place, drafts.value[place]])))

  /** Takes one from the server, unless this browser has something newer. */
  function take(raw: RawDraft): string[] {
    const place = fromServer(raw, live.me)
    const changed: string[] = []
    const before = Object.keys(drafts.value).find((p) => drafts.value[p]!.id === raw.id)
    if (before !== undefined) {
      const mine = drafts.value[before]!
      const same = fromServer(toServer(before, mine), live.me) === place
      // An event about an older change can come late.
      if (isNew(mine) || raw.timestamp < second(mine.at)) return changed
      if (same) {
        if (tidy(mine.text) !== raw.content) drafts.value[before] = { ...mine, text: raw.content, at: raw.timestamp * 1000, saved: raw.timestamp * 1000 }
        return [before]
      }
      delete drafts.value[before]
      changed.push(before)
    }
    if (place === undefined) return changed
    const there = drafts.value[place]
    if (there?.text.trim()) {
      const newer = raw.timestamp > second(there.at)
      if (!newer) {
        // Going on with the one here changes the one there.
        if (!there.id && !waiting.has(place)) {
          there.id = raw.id
          if (tidy(there.text) === raw.content) there.saved = there.at
          else later(place)
          changed.push(place)
        }
        return changed
      }
      if (there.id && isNew(there)) return changed
    } else if (there?.id && isNew(there)) return changed // it's being deleted
    drafts.value[place] = { text: raw.content, at: raw.timestamp * 1000, saved: raw.timestamp * 1000, id: raw.id, ...(raw.topic && { name: raw.topic }) }
    return [...changed, place]
  }
  /** After a start: what the server has now, whatever happened meanwhile. */
  function begin(all: RawDraft[]) {
    const byId = new Map(all.map((raw) => [raw.id, raw]))
    const changed: string[] = []
    for (const [place, draft] of Object.entries(drafts.value)) {
      const theirs = draft.id ? byId.get(draft.id) : undefined
      if (draft.id && !theirs) {
        if (!isNew(draft) || !draft.text.trim()) delete drafts.value[place] // deleted elsewhere
        else draft.id = undefined
        changed.push(place)
      } else if (theirs && (!isNew(draft) || theirs.timestamp > second(draft.at))) {
        draft.at = draft.saved = Math.min(draft.at, theirs.timestamp * 1000) // so that theirs counts
      }
    }
    // The oldest first, so that the newest of a place stays.
    for (const raw of [...all].sort((a, b) => a.timestamp - b.timestamp || a.id - b.id)) changed.push(...take(raw))
    store(...new Set(changed))
    for (const [place, draft] of Object.entries(drafts.value)) if (isNew(draft)) later(place)
  }

  watch(() => live.drafts, (all) => {
    if (!all) return
    if (on()) begin(all)
    else turnedOff()
  }, { immediate: true, flush: 'sync' })
  watch(() => live.connected, (yes) => {
    if (yes) void flush()
  })
  /** The server deleted its own. This browser keeps what it has. */
  function turnedOff() {
    for (const draft of Object.values(drafts.value)) draft.id = draft.saved = undefined
    store(...Object.keys(drafts.value))
    waiting.clear()
  }
  async function turnedOn() {
    const person = live.me
    try {
      const answer = await zulip('get', '/drafts', {})
      if (person === live.me && on()) begin((answer.drafts ?? []) as RawDraft[])
    } catch {
      // The next start brings them.
    }
  }
  live.listen({
    event(event) {
      if (event.type === 'user_settings' && event.property === 'enable_drafts_synchronization') {
        if (event.value) void turnedOn()
        else turnedOff()
      }
      if (event.type !== 'drafts' || !on()) return
      if (event.op === 'remove') {
        for (const [place, draft] of Object.entries(drafts.value)) {
          if (draft.id !== event.draft_id) continue
          if (isNew(draft) && draft.text.trim()) draft.id = undefined
          else delete drafts.value[place]
          store(place)
        }
      } else for (const raw of (event.drafts ?? [event.draft]) as RawDraft[]) store(...take(raw))
    },
    restarted: () => {},
  })
  /** The page closes, so nothing can wait for an answer. */
  function leave() {
    clearTimeout(timer)
    for (const place of [...waiting]) void send(place, live.me, true)
  }
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') void flush()
  })
  beforeLeaving(flush)
  return { later, leave, forget: () => {
    clearTimeout(timer)
    waiting.clear()
  } }
}
