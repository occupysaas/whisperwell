import { computed, ref, shallowRef } from 'vue'
import { isRead, sameEmoji, type Message, type Reaction, type Submessage } from './message'
import { withChange } from './poll'

export interface Page {
  messages: Message[]
  /** The message that was asked for. Larger than any if everything is read. */
  anchor: number
  oldest: boolean
  newest: boolean
}
export interface Question { anchor: number | 'first_unread' | 'newest'; before: number; after: number; without?: boolean }
export type Load = (question: Question) => Promise<Page>

/** Messages in the page at most, and how many come at once. */
export const most = 400
export const step = 100

/**
 * A window onto the messages of one view. It grows where someone scrolls, and what is
 * far from there is dropped, so that years of messages stay fast.
 */
export function useHistory(load: Load) {
  const messages = shallowRef<Message[]>([])
  const status = ref<'loading' | 'ready' | 'failed'>('loading')
  /** Whether nothing is older or newer than what is here. */
  const oldest = ref(false)
  const newest = ref(false)
  const busy = ref<'older' | 'newer' | 'all'>()
  /** Loading more failed. It is tried again when someone asks. */
  const stuck = ref(false)
  /** Where the line above the first unread message is. */
  const firstUnread = ref<number>()
  // What happens while an answer is on its way may not be in it, and is done again.
  // Each request has its own list, as what came before it is in its answer.
  interface Meanwhile { arrived: Message[]; changes: ((m: Message) => Message)[]; gone: Set<number> }
  const asking = new Set<Meanwhile>()
  let latest = 0

  async function ask(question: Question) {
    const meanwhile: Meanwhile = { arrived: [], changes: [], gone: new Set() }
    asking.add(meanwhile)
    try {
      const page = await load(question)
      // What arrived has had only the changes after it.
      const known = new Map(meanwhile.arrived.map((m) => [m.id, m]))
      return { ...page, messages: page.messages.filter((m) => !meanwhile.gone.has(m.id)).map((m) => known.get(m.id) ?? meanwhile.changes.reduce((now, change) => change(now), m)), arrived: meanwhile.arrived }
    } finally {
      asking.delete(meanwhile)
    }
  }
  function add(more: Message[], end: 'older' | 'newer') {
    const known = new Set(messages.value.map((m) => m.id))
    const all = [...messages.value, ...more.filter((m) => !known.has(m.id))].sort((a, b) => a.id - b.id)
    const extra = all.length - most
    if (extra > 0 && end === 'older') newest.value = false
    if (extra > 0 && end === 'newer') oldest.value = false
    messages.value = extra <= 0 ? all : end === 'older' ? all.slice(0, most) : all.slice(extra)
  }
  function catchUp(arrived: Message[]) {
    const last = messages.value.at(-1)?.id ?? 0
    if (newest.value) add(arrived.filter((m) => m.id > last), 'newer')
  }
  function show(page: Page) {
    messages.value = page.messages
    oldest.value = page.oldest
    newest.value = page.newest
  }

  /** Forgets everything, for another view. */
  function reset() {
    latest++
    messages.value = []
    status.value = 'loading'
    busy.value = undefined
    stuck.value = false
    firstUnread.value = undefined
  }

  /** Opens at a message, the first unread one or the newest. Says where that is. */
  async function open(anchor: Question['anchor'], around = step / 2): Promise<number | undefined> {
    const mine = ++latest
    busy.value = undefined
    stuck.value = false
    status.value = 'loading'
    try {
      const page = await ask({ anchor, before: around, after: around })
      if (mine !== latest) return
      show(page)
      firstUnread.value = page.messages.find((m) => m.id >= page.anchor && !isRead(m))?.id
      catchUp(page.arrived)
      status.value = 'ready'
      return page.anchor
    } catch {
      if (mine === latest) status.value = 'failed'
    }
  }

  /** Asks again for what is here, after a break in which anything can have happened. */
  async function refresh(anchor: number) {
    const mine = ++latest
    busy.value = 'all'
    try {
      const page = await ask({ anchor, before: most / 2, after: most / 2 - 1 })
      if (mine !== latest) return
      show(page)
      catchUp(page.arrived)
      busy.value = undefined
    } catch {
      if (mine !== latest) return
      reset()
      status.value = 'failed'
    }
  }

  async function more(end: 'older' | 'newer') {
    const edge = messages.value.at(end === 'older' ? 0 : -1)
    if (status.value !== 'ready' || busy.value || stuck.value || !edge || (end === 'older' ? oldest : newest).value) return
    const mine = latest
    busy.value = end
    try {
      const page = await ask({ anchor: edge.id, before: end === 'older' ? step : 0, after: end === 'older' ? 0 : step, without: true })
      if (mine !== latest) return
      if (end === 'older') oldest.value = page.oldest
      else newest.value = page.newest
      add(page.messages, end)
      catchUp(page.arrived)
    } catch {
      if (mine === latest) stuck.value = true
    } finally {
      if (mine === latest) busy.value = undefined
    }
  }
  function retry() {
    stuck.value = false
  }

  /**
   * A message that was just sent. `away` is whether nobody is looking, and `place` the
   * message at the top of the screen.
   */
  function arrive(message: Message, away: boolean, place?: number) {
    for (const meanwhile of asking) meanwhile.arrived.push(message)
    if (status.value !== 'ready' || !newest.value) return
    // Full, and someone reads where messages would be dropped. It loads later.
    if (messages.value.length >= most && place !== undefined && messages.value[step]!.id > place) return void (newest.value = false)
    const allRead = messages.value.every(isRead)
    add([message], 'newer')
    if (away && allRead && !isRead(message)) firstUnread.value = message.id
  }

  function change(how: (m: Message) => Message) {
    for (const meanwhile of asking) {
      meanwhile.changes.push(how)
      meanwhile.arrived = meanwhile.arrived.map(how)
    }
    if (messages.value.some((m) => how(m) !== m)) messages.value = messages.value.map(how)
  }
  /** A new text, already as HTML. */
  function edit(id: number, content: string, flags: string[], time: number, parts?: Message['whisperwell_parts']) {
    change((m) => (m.id === id ? { ...m, content, flags, last_edit_timestamp: time, whisperwell_parts: parts } : m))
  }
  /** Shows a message with the previews of its links. Nobody edited it. */
  function redraw(id: number, content: string) {
    change((m) => (m.id === id ? { ...m, content } : m))
  }
  function move(ids: Set<number>, channel: number, name: string, topic: string, time?: number) {
    change((m) => ids.has(m.id) ? { ...m, stream_id: channel, display_recipient: name, subject: topic,
      last_moved_timestamp: time ?? m.last_moved_timestamp } : m)
  }
  function remove(ids: Set<number>) {
    for (const meanwhile of asking) {
      for (const id of ids) meanwhile.gone.add(id)
      meanwhile.arrived = meanwhile.arrived.filter((m) => !ids.has(m.id))
    }
    if (firstUnread.value !== undefined && ids.has(firstUnread.value)) firstUnread.value = messages.value.find((m) => m.id > firstUnread.value! && !ids.has(m.id) && !isRead(m))?.id
    if (messages.value.some((m) => ids.has(m.id))) messages.value = messages.value.filter((m) => !ids.has(m.id))
  }
  /** Adds or removes a reaction. Doing it twice changes nothing. */
  function react(id: number, reaction: Reaction, on: boolean) {
    const its = (r: Reaction) => r.user_id === reaction.user_id && sameEmoji(r, reaction)
    change((m) => {
      const now = m.reactions ?? []
      if (m.id !== id || now.some(its) === on) return m
      return { ...m, reactions: on ? [...now, reaction] : now.filter((r) => !its(r)) }
    })
  }
  /** Adds a change to a poll. The same one again changes nothing. */
  function submit(one: Submessage) {
    change((m) => {
      const now = m.submessages ?? []
      const then = m.id === one.message_id ? withChange(now, one) : now
      return then === now ? m : { ...m, submessages: then }
    })
  }
  /** What people did with a message, from the server. */
  function answers(id: number, { reactions, submessages }: Pick<Message, 'reactions' | 'submessages'>) {
    change((m) => (m.id === id ? { ...m, reactions, submessages } : m))
  }
  function flag(ids: Set<number> | 'all', name: string, on: boolean) {
    change((m) => (ids === 'all' || ids.has(m.id)) && m.flags.includes(name) !== on
      ? { ...m, flags: on ? [...m.flags, name] : m.flags.filter((f) => f !== name) } : m)
  }

  return { messages, status, oldest, newest, busy, stuck, firstUnread, empty: computed(() => status.value === 'ready' && !messages.value.length), reset, open, refresh, more, retry, arrive, flag, react, submit, answers, edit, redraw, move, remove }
}
