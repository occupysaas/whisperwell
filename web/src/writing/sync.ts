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
 * place, the newest counts. Nothing touches what someone is writing just now. */
export function useSync(drafts: Ref<Drafts>) {
  const live = useLiveStore()
  const on = () => live.ready && live.settings.enable_drafts_synchronization !== false
  const isBusy = (d: Draft) => isNew(d) && Date.now() - d.at < 10_000
  const store = (...places: string[]) => saveDrafts(live.me, Object.fromEntries(places.map((place) => [place, drafts.value[place]])))

  /** When each place is due. */
  const waiting = new Map<string, number>()
  let timer: ReturnType<typeof setTimeout> | undefined
  function wait() {
    clearTimeout(timer)
    // Without a connection they wait for it.
    if (waiting.size && on() && live.connected) timer = setTimeout(() => void flush(Date.now()), Math.max(0, Math.min(...waiting.values()) - Date.now()))
  }
  function later(place: string, time = 2000) {
    waiting.set(place, Date.now() + time)
    wait()
  }
  /** Answers from before it changed don't count: another person, or no syncing for a time. */
  let era = 0
  function forget() {
    era++
    waiting.clear()
    clearTimeout(timer)
  }

  let line: Promise<unknown> = Promise.resolve()
  const inLine = (work: () => Promise<unknown>) => (line = line.then(work).catch(() => {}))
  /** Sends what is due. Other tabs wait meanwhile, so that none saves a draft twice. */
  const flush = (until = Infinity) => inLine(async () => {
    const mine = era
    const due = [...waiting].filter(([, at]) => at <= until).map(([place]) => place)
    if (!due.length || !on() || !live.connected) return // it's sent when the server is back
    for (const place of due) waiting.delete(place)
    const work = async () => {
      for (const place of due) if (mine === era) await send(place)
    }
    // Browsers have locks only on secure pages.
    await (navigator.locks ? navigator.locks.request('whisperwell.drafts', work) : work())
  }).finally(wait)

  async function send(place: string, leaving = false) {
    const mine = era
    const draft = drafts.value[place]
    if (!draft) return
    const stored = readDrafts(live.me)[place] // another tab can be ahead
    if (stored && !draft.id && !draft.making) Object.assign(draft, { id: stored.id, making: stored.making })
    if (stored?.saved === draft.at) draft.saved = draft.at
    if (!isNew(draft)) return
    const { at, text } = draft
    // Browsers refuse longer texts with keepalive. The next start sends those.
    const more = { keepalive: leaving, signal: AbortSignal.timeout(20_000) }
    try {
      if (!draft.id && draft.making) {
        if (leaving) return // the next start finds out
        // Nobody knows whether an earlier request saved it.
        const answer = await zulip('get', '/drafts', { signal: more.signal })
        if (mine !== era) return
        const made = ((answer.drafts ?? []) as RawDraft[]).find((raw) => isMade(drafts.value[place], raw))
        const now = drafts.value[place]
        if (!now) return
        now.making = undefined
        if (made) now.id = made.id
        store(place)
      }
      let id = drafts.value[place]?.id
      if (!text.trim()) {
        if (id) await zulip('delete', '/drafts/{draft_id}', { path: { draft_id: id }, ...more })
        id = undefined
      } else {
        if (text.length > live.limits.text) return // it stays in this browser until it's shorter
        const raw = { ...toServer(place, draft), content: text, timestamp: at / 1000 }
        if (id) await zulip('patch', '/drafts/{draft_id}', { path: { draft_id: id }, values: { draft: raw }, ...more })
        else {
          draft.making = { at, place: fromServer(raw, live.me), text: tidy(text) }
          store(place)
          id = (await zulip('post', '/drafts', { values: { drafts: [raw] }, ...more })).ids?.[0]
        }
      }
      if (mine === era) done(place, at, id)
    } catch (error) {
      const now = drafts.value[place]
      if (mine !== era || !now) return
      if (!(error instanceof ZulipError) || error.status >= 500 || error.status === 429) return later(place, 30_000)
      now.making = undefined
      if (error.status === 404) { // it was deleted elsewhere
        if (!text.trim()) return done(place, at)
        now.id = undefined
        later(place, 0)
      } // otherwise this browser keeps it, and the next change is tried again
      store(place)
    }
  }
  function done(place: string, at: number, id?: number) {
    const now = drafts.value[place]
    if (!now) return
    now.making = undefined
    now.id = id
    if (now.at === at) now.saved = at
    store(place)
  }
  /** The server has this one because of a request from here. */
  const isMade = (draft: Draft | undefined, raw: RawDraft) => !!draft?.making && second(draft.making.at) === raw.timestamp && draft.making.place === fromServer(raw, live.me) && draft.making.text === raw.content

  /** Takes one from the server, unless this browser has something newer. Gives the places that changed. */
  function take(raw: RawDraft): string[] {
    const place = fromServer(raw, live.me)
    const changed: string[] = []
    const made = Object.keys(drafts.value).find((p) => isMade(drafts.value[p], raw))
    if (made !== undefined) {
      done(made, drafts.value[made]!.making!.at, raw.id)
      if (isNew(drafts.value[made]!)) later(made)
      return changed
    }
    const before = Object.keys(drafts.value).find((p) => drafts.value[p]!.id === raw.id)
    if (before !== undefined) {
      const mine = drafts.value[before]!
      // An event about an older change can come late.
      if (isBusy(mine) || raw.timestamp < second(mine.at) || (isNew(mine) && raw.timestamp === second(mine.at))) return changed
      if (fromServer(toServer(before, mine), live.me) === place) {
        if (tidy(mine.text) !== raw.content) drafts.value[before] = { ...mine, text: raw.content, at: raw.timestamp * 1000, saved: raw.timestamp * 1000 }
        return [before]
      }
      delete drafts.value[before]
      changed.push(before)
    }
    if (place === undefined) return changed
    const there = drafts.value[place]
    if (there && (there.text.trim() || isNew(there))) {
      if (isBusy(there) || raw.timestamp <= second(there.at)) {
        // Going on with the one here changes the one there.
        if (there.text.trim() && !there.id && !there.making) {
          there.id = raw.id
          if (tidy(there.text) === raw.content) there.saved = there.at
          else later(place)
          changed.push(place)
        }
        return changed
      }
      if (there.id && isNew(there)) return changed
    }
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
      } else if (theirs && !isNew(draft)) draft.at = draft.saved = Math.min(draft.at, theirs.timestamp * 1000) // so that theirs counts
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
    // First come the events from meanwhile.
    if (yes) for (const place of waiting.keys()) later(place)
  })
  /** The server deleted its own. This browser keeps what it has. */
  function turnedOff() {
    forget()
    for (const draft of Object.values(drafts.value)) draft.id = draft.saved = draft.making = undefined
    store(...Object.keys(drafts.value))
  }
  let heard = 0
  const turnedOn = (mine = era) => inLine(async () => {
    if (mine !== era || !on()) return
    try {
      const before = heard
      const answer = await zulip('get', '/drafts', {})
      if (mine !== era || !on()) return
      if (before === heard) return begin((answer.drafts ?? []) as RawDraft[])
      setTimeout(() => void turnedOn(mine), 1000) // one came or went meanwhile
    } catch {
      setTimeout(() => void turnedOn(mine), 30_000)
    }
  })
  live.listen({
    event(event) {
      if (event.type === 'user_settings' && event.property === 'enable_drafts_synchronization') {
        if (event.value) void turnedOn()
        else turnedOff()
      }
      if (event.type !== 'drafts' || !on()) return
      heard++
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
    if (on()) for (const place of waiting.keys()) void send(place, true)
    waiting.clear()
  }
  addEventListener('pageshow', (event) => {
    // The browser kept the page, and someone came back to it.
    if (event.persisted) for (const [place, draft] of Object.entries(drafts.value)) if (isNew(draft)) later(place)
  })
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') void flush()
  })
  beforeLeaving(flush)
  return { later, leave, forget }
}
