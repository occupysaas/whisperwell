import { computed, ref, shallowRef } from 'vue'
import { isRead, type Message } from './message'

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
  const busy = ref<'older' | 'newer'>()
  /** Loading more failed. It is tried again when someone asks. */
  const stuck = ref(false)
  /** Where the line above the first unread message is. */
  const firstUnread = ref<number>()
  // What arrives while an answer is on its way may not be in it.
  let arrived: Message[] = []
  let latest = 0

  function add(more: Message[], end: 'older' | 'newer') {
    const known = new Set(messages.value.map((m) => m.id))
    const all = [...messages.value, ...more.filter((m) => !known.has(m.id))].sort((a, b) => a.id - b.id)
    const extra = all.length - most
    if (extra > 0 && end === 'older') newest.value = false
    if (extra > 0 && end === 'newer') oldest.value = false
    messages.value = extra <= 0 ? all : end === 'older' ? all.slice(0, most) : all.slice(extra)
  }
  function takeArrived() {
    const last = messages.value.at(-1)?.id ?? 0
    if (newest.value) add(arrived.filter((m) => m.id > last), 'newer')
    arrived = []
  }

  /** Opens at a message, the first unread one or the newest. Says where that is. */
  async function open(anchor: Question['anchor'], around = step / 2): Promise<number | undefined> {
    const mine = ++latest
    busy.value = undefined
    stuck.value = false
    status.value = 'loading'
    try {
      const page = await load({ anchor, before: around, after: around })
      if (mine !== latest) return
      messages.value = page.messages
      oldest.value = page.oldest
      newest.value = page.newest
      firstUnread.value = page.messages.find((m) => m.id >= page.anchor && !isRead(m))?.id
      takeArrived()
      status.value = 'ready'
      return page.anchor
    } catch {
      if (mine === latest) status.value = 'failed'
    }
  }

  /** Asks again for what is here, after a break in which anything can have happened. */
  async function refresh(anchor: number) {
    const mine = ++latest
    busy.value = undefined
    const page = await load({ anchor, before: most / 2, after: most / 2 - 1 })
    if (mine !== latest) return
    messages.value = page.messages
    oldest.value = page.oldest
    newest.value = page.newest
    takeArrived()
  }

  async function more(end: 'older' | 'newer') {
    const edge = messages.value.at(end === 'older' ? 0 : -1)
    if (status.value !== 'ready' || busy.value || stuck.value || !edge || (end === 'older' ? oldest : newest).value) return
    const mine = latest
    busy.value = end
    try {
      const page = await load({ anchor: edge.id, before: end === 'older' ? step : 0, after: end === 'older' ? 0 : step, without: true })
      if (mine !== latest) return
      if (end === 'older') oldest.value = page.oldest
      else newest.value = page.newest
      add(page.messages, end)
      if (end === 'newer') takeArrived()
    } catch {
      if (mine === latest) stuck.value = true
    } finally {
      if (mine === latest) busy.value = undefined
    }
  }
  function retry() {
    stuck.value = false
  }

  /** A message that was just sent. `away` is whether nobody is looking. */
  function arrive(message: Message, away: boolean) {
    if (status.value === 'loading' || busy.value === 'newer') arrived.push(message)
    if (status.value !== 'ready' || !newest.value) return
    const allRead = messages.value.every(isRead)
    add([message], 'newer')
    if (away && allRead && !isRead(message)) firstUnread.value = message.id
  }

  function flag(ids: Set<number> | 'all', name: string, on: boolean) {
    const change = (m: Message) => (ids === 'all' || ids.has(m.id)) && m.flags.includes(name) !== on
      ? { ...m, flags: on ? [...m.flags, name] : m.flags.filter((f) => f !== name) } : m
    arrived = arrived.map(change)
    if (messages.value.some((m) => change(m) !== m)) messages.value = messages.value.map(change)
  }

  return { messages, status, oldest, newest, busy, stuck, firstUnread, empty: computed(() => status.value === 'ready' && !messages.value.length), open, refresh, more, retry, arrive, flag }
}
