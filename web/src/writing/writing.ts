import { defineStore } from 'pinia'
import { computed, reactive, ref, watch } from 'vue'
import { personHeader } from '../api/person'
import { zulip, ZulipError } from '../api/zulip'
import { pause } from '../live/queue'
import { useLiveStore } from '../live/live'
import { narrowOf, type View } from '../messages/addresses'
import type { Message } from '../messages/message'
import { keepDrafts, placeOf, readDrafts, saveDraft, storageKey, type Draft, type Drafts } from './drafts'
import { tidy } from './edit'
import { useSync } from './sync'

/** A message on its way. */
export interface Sending {
  local: string
  person: number
  view: View
  /** The box that it came from. */
  place: string
  text: string
  /** `checking`: nobody knows whether it arrived. `unsure`: the server doesn't have it. */
  state: 'sending' | 'checking' | 'unsure'
  /** The newest message before it. */
  after: number
  id?: number
  /** Its text is in the box again. */
  back?: boolean
  /** Its topic moved meanwhile, so it can be in either place. */
  moved?: boolean
}
/** A file on its way, or what went wrong with it. */
export interface Upload { key: number; person: number; place: string; name: string; percent: number; problem?: 'tooLarge' | 'full' | 'failed'; stop: () => void }

const wait = (time: number) => new Promise((resolve) => setTimeout(resolve, time))
const atOnce = 3 // the server takes five of one person

/** What someone writes, everywhere: drafts, messages on their way, and files. */
export const useWritingStore = defineStore('writing', () => {
  const live = useLiveStore()
  const drafts = ref<Drafts>({})
  const sending = ref<Sending[]>([])
  const uploads = ref<Upload[]>([])
  /** Why the server refused the last message of a place, in its words. */
  const refusals = ref<Record<string, string>>({})
  /** Messages that someone is changing: the text before, and as it is now. They last as long as the page. */
  const edits = ref<Record<number, { before: string; text: string }>>({})
  /** The place whose box gets the focus when it opens. */
  const focus = ref<string>()

  // Drafts. They are saved here soon after a change, and at the latest when the page closes.
  const unsaved = new Set<string>()
  let timer: ReturnType<typeof setTimeout> | undefined
  let person = live.me
  if (person) {
    keepDrafts(person)
    drafts.value = readDrafts(person)
  }
  const sync = useSync(drafts)
  function save() {
    clearTimeout(timer)
    timer = undefined
    if (person) for (const place of unsaved) saveDraft(person, place, drafts.value[place])
    unsaved.clear()
  }
  function write(place: string, change: Partial<Draft>) {
    const old = drafts.value[place]
    // Always later than the change before it. The server counts in seconds.
    const at = Math.max(Date.now(), old ? old.at + (old.at === old.saved ? 1000 : 1) : 0)
    drafts.value[place] = { text: '', ...old, ...change, at }
    unsaved.add(place)
    sync.later(place)
    timer ??= setTimeout(save, 300)
  }
  /** Takes what someone writes, and what is on its way, along with a topic. */
  function follow(old: View, now: View) {
    const [from, to] = [placeOf(old, live.me), placeOf(now, live.me)]
    if (from === to) return
    for (const one of sending.value) {
      if (placeOf(one.view, one.person) !== from) continue
      one.view = now
      one.moved = true
      if (one.place === from) one.place = to
    }
    for (const file of uploads.value) if (file.place === from) file.place = to
    const text = drafts.value[from]?.text
    if (!text) return
    write(to, { text: [drafts.value[to]?.text, text].filter(Boolean).join('\n\n'), ...(now.kind === 'channel' && { name: now.topic }) })
    write(from, { text: '' })
    save()
  }
  watch(() => live.me, (now) => {
    save() // signing out on purpose deletes them afterwards
    sync.forget()
    edits.value = {}
    for (const one of sending.value) if (one.id === undefined) giveBack(one)
    person = now
    if (now) keepDrafts(now)
    for (const upload of uploads.value) upload.stop()
    drafts.value = now ? readDrafts(now) : {}
    sending.value = []
    uploads.value = []
    refusals.value = {}
  }, { flush: 'sync' })
  // Another tab wrote something. What was typed here after that counts.
  addEventListener('storage', (event) => {
    if (!person || event.key !== storageKey(person)) return
    const theirs = readDrafts(person)
    for (const place of new Set([...Object.keys(theirs), ...Object.keys(drafts.value)])) {
      if (unsaved.has(place) && !(theirs[place] && theirs[place].at > drafts.value[place]!.at)) continue
      // One from the server that only this tab has goes with an event.
      if (!theirs[place] && drafts.value[place]!.id && drafts.value[place]!.at === drafts.value[place]!.saved) continue
      unsaved.delete(place)
      if (theirs[place]) drafts.value[place] = theirs[place]
      else delete drafts.value[place]
    }
  })
  addEventListener('pagehide', (event) => {
    if (!event.persisted) for (const one of sending.value) if (one.id === undefined) giveBack(one)
    save()
    sync.leave()
  })

  const drop = (one: Sending) => (sending.value = sending.value.filter((s) => s.local !== one.local))
  /** Puts the text of a message back into its box, before what is there now. */
  function giveBack(one: Sending) {
    if (one.back) return
    one.back = true
    if (one.person !== live.me) {
      // The session ended meanwhile. They find it when they sign in again.
      const before = readDrafts(one.person)[one.place]
      return saveDraft(one.person, one.place, { ...before, text: [one.text, before?.text].filter(Boolean).join('\n\n'), at: Date.now() })
    }
    const now = drafts.value[one.place]
    write(one.place, { text: [one.text, now?.text].filter((t) => t?.trim()).join('\n\n'), ...(one.view.kind === 'channel' && !one.place.includes(' ') && { topic: one.view.topic }) })
    save()
  }

  /** Messages of one place go one after the other, so that they stay in order. */
  const lines = new Map<string, Promise<void>>()
  function send(view: View, place: string, text: string) {
    const one: Sending = reactive({ local: crypto.getRandomValues(new Uint32Array(3)).join('.'), person: live.me, view, place, text: tidy(text), state: 'sending', after: live.sendingFrom().newest })
    sending.value.push(one)
    delete refusals.value[place]
    write(place, { text: '' })
    save()
    queue(one)
    return one
  }
  function queue(one: Sending) {
    const at = placeOf(one.view, one.person)
    lines.set(at, (lines.get(at) ?? Promise.resolve()).then(() => attempt(one)))
  }
  async function attempt(one: Sending) {
    if (one.person !== live.me) return giveBack(one)
    try {
      const { queue: from } = live.sendingFrom()
      const to = one.view.kind === 'direct' ? { type: 'direct' as const, to: one.view.people } : { type: 'channel' as const, to: one.view.channel, topic: one.view.topic ?? '' }
      const answer = await zulip('post', '/messages', { values: { ...to, content: one.text, ...(from && { queue_id: from, local_id: one.local }), read_by_sender: true } })
      one.id = answer.id!
      known.add(one.id)
      setTimeout(() => void bring(one), 2000)
    } catch (error) {
      if (error instanceof ZulipError && error.status < 500) {
        drop(one)
        giveBack(one)
        if (one.person === live.me) refusals.value[one.place] = error.message
      } else {
        one.state = 'checking'
        void look(one)
      }
    }
  }
  const here = (one: Sending) => one.person === live.me && sending.value.some((s) => s.local === one.local)
  /** Shows a message that arrived, if no event has. */
  async function bring(one: Sending) {
    for (let n = 1; here(one); n++) {
      try {
        const { message } = await zulip('get', '/messages/{message_id}', { path: { message_id: one.id! }, values: { apply_markdown: true, allow_empty_topic_name: true } })
        if (here(one)) live.deliver(message as unknown as Message)
        return
      } catch (error) {
        if (error instanceof ZulipError && error.status < 500) return void drop(one) // someone deleted it
        await wait(pause(n))
      }
    }
  }
  /** Finds out whether the server got a message whose answer never came. */
  async function look(one: Sending) {
    for (let n = 1; ; n++) {
      await wait(n === 1 ? 2000 : pause(n))
      if (!here(one) || one.id !== undefined) return
      // The same text can be on its way once more, and what arrived could be that one.
      if (sending.value.some((s) => s !== one && s.state === 'sending' && s.id === undefined && s.text === one.text && s.place === one.place)) continue
      try {
        const narrow = [...(one.moved ? [] : narrowOf(one.view, live.me)), { operator: 'sender', operand: live.me }]
        const page = await zulip('get', '/messages', { values: { narrow, anchor: String(one.after), include_anchor: false, num_before: 0, num_after: 100, apply_markdown: false, client_gravatar: false, allow_empty_topic_name: true } })
        if (!here(one) || one.id !== undefined) return
        const taken = new Set([...known, ...sending.value.map((s) => s.id)])
        const found = (page.messages as unknown as Message[]).find((m) => m.content === one.text && !taken.has(m.id))
        if (!found) one.state = 'unsure'
        else {
          one.id = found.id
          known.add(one.id)
          await bring(one)
        }
        return
      } catch {
        // Still no connection.
      }
    }
  }
  function again(one: Sending) {
    one.state = 'sending'
    queue(one)
  }
  function takeBack(one: Sending) {
    drop(one)
    giveBack(one)
  }
  /** Own messages that this page has shown. */
  const known = new Set<number>()
  live.listen({
    event(event) {
      if (event.type !== 'message') return
      const { id, sender_id: sender } = event.message as Message
      if (sender !== live.me) return
      known.add(id)
      sending.value = sending.value.filter((one) => one.id !== id && one.local !== event.local_message_id)
    },
    restarted() {
      // The view asks for everything again, with what arrived.
      sending.value = sending.value.filter((one) => one.id === undefined)
    },
  })

  // Files. The box that is open puts the link where the cursor is.
  let box: { place: () => string; insert: (text: string) => void } | undefined
  function open(now: NonNullable<typeof box>) {
    box = now
    return () => {
      if (box === now) box = undefined
    }
  }
  let count = 0
  const waiting: { upload: Upload; file: File }[] = []
  let busy = 0
  const remove = (upload: Upload) => (uploads.value = uploads.value.filter((u) => u.key !== upload.key))
  function add(place: string, files: Iterable<File>) {
    for (const file of files) {
      const upload: Upload = reactive({ key: ++count, person: live.me, place, name: file.name, percent: 0, stop: () => remove(upload) })
      if (file.size > live.limits.file * 1024 * 1024) upload.problem = 'tooLarge'
      else waiting.push({ upload, file })
      uploads.value.push(upload)
    }
    next()
  }
  function next() {
    while (busy < atOnce && waiting.length) {
      const { upload, file } = waiting.shift()!
      if (uploads.value.some((u) => u.key === upload.key)) start(upload, file)
    }
  }
  function start(upload: Upload, file: File) {
    busy++
    const request = new XMLHttpRequest() // fetch doesn't tell how far an upload is
    const form = new FormData()
    form.append('filename', file)
    request.open('POST', '/json/user_uploads')
    for (const [name, value] of Object.entries(personHeader())) request.setRequestHeader(name, value)
    request.upload.onprogress = (e) => (upload.percent = e.total ? Math.floor((99 * e.loaded) / e.total) : 0)
    upload.stop = () => {
      remove(upload)
      request.abort()
    }
    request.onloadend = () => {
      busy--
      next()
      if (!uploads.value.some((u) => u.key === upload.key) || upload.person !== live.me) return
      let answer: { url?: string; filename?: string; code?: string } = {}
      try {
        answer = JSON.parse(request.responseText) as typeof answer
      } catch {
        // No answer, or one of something between here and the server.
      }
      if (request.status !== 200 || !answer.url) {
        upload.problem = answer.code === 'REALM_UPLOAD_QUOTA' ? 'full' : 'failed'
        return
      }
      remove(upload)
      const link = `[${(answer.filename ?? upload.name).replace(/[[\]\\\n]/g, '_')}](${answer.url})`
      if (box?.place() === upload.place) box.insert(link)
      else {
        const text = drafts.value[upload.place]?.text ?? ''
        write(upload.place, { text: text && !/\s$/.test(text) ? `${text}\n${link}` : text + link })
      }
    }
    request.send(form)
  }

  const enterSends = computed(() => live.settings.enter_sends !== false)
  const setEnterSends = (value: boolean) => live.saveSetting('enter_sends', value)

  return { edits, drafts, follow, write, save, sending, send, again, takeBack, refusals, uploads, add, open, focus, enterSends, setEnterSends }
})
