<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { zulip, ZulipError } from '../api/zulip'
import { announce, useCollected } from '../app/announce'
import { useDates } from '../app/dates'
import { useShortcuts } from '../app/shortcuts'
import { deletedIn, policies, useLiveStore, type Policy, type RawChannel } from '../live/live'
import { useNames } from '../navigation/names'
import { messageText } from '../notifications/rules'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import ComposeBox from '../writing/ComposeBox.vue'
import NoteLine from './NoteLine.vue'
import TypingLine from './TypingLine.vue'
import { placeOf } from '../writing/drafts'
import { fenceFor } from '../writing/edit'
import SendingRow from '../writing/SendingRow.vue'
import { personText } from '../writing/suggest'
import { useWritingStore } from '../writing/writing'
import { mayDelete, mayEdit, moveRights } from './allowed'
import { addressOf, belongs, hashOf, narrowOf, others, viewAt, viewOf, type View } from './addresses'
import { useHistory, type Page } from './history'
import PersonStatus from '../people/PersonStatus.vue'
import PersonOnline from '../people/PersonOnline.vue'
import { shownPerson } from '../people/profile'
import NameButton from '../ui/NameButton.vue'
import EmojiDialog from '../writing/EmojiDialog.vue'
import type { Emoji } from '../writing/emoji'
import { isRead, sameEmoji, type Message, type Reaction, type Submessage } from './message'
import IconButton from '../ui/IconButton.vue'
import ScheduleDialog from '../scheduled/ScheduleDialog.vue'
import DeleteTopicDialog from './DeleteTopicDialog.vue'
import MoveDialog from './MoveDialog.vue'
import { moveOf } from './move'
import MessageRow from './MessageRow.vue'
import { usePlace, type Seen } from './place'
import { useReading } from './reading'
import { rowsOf } from './rows'

const { t, locale } = useI18n()
const { formatDate, formatSoon } = useDates()
const route = useRoute()
const router = useRouter()
const live = useLiveStore()
const box = useTemplateRef<HTMLElement>('box')
const list = useTemplateRef<HTMLElement>('list')
const heading = useTemplateRef<HTMLElement>('heading')

const at = computed(() => viewAt(route.params, route.query))
const view = computed(() => at.value?.view)
/** Changes with the view, but not with the names in its address. */
const key = computed(() => JSON.stringify(view.value))
const channel = computed(() => (view.value?.kind === 'channel' ? live.channels.get(view.value.channel) : undefined))
const missing = ref(false)

const history = useHistory(async (q): Promise<Page> => {
  const page = await zulip('get', '/messages', { values: {
    narrow: narrowOf(view.value!, live.me), anchor: String(q.anchor), num_before: q.before, num_after: q.after,
    include_anchor: !q.without, client_gravatar: false, apply_markdown: true, allow_empty_topic_name: true,
  } })
  return { messages: page.messages as unknown as Message[], anchor: page.anchor ?? 0, oldest: !!page.found_oldest, newest: !!page.found_newest }
})
const { messages, status, oldest, newest, busy, stuck, firstUnread, empty } = history
const rows = computed(() => rowsOf(messages.value, live.me, firstUnread.value))
const reading = useReading()

const looking = () => document.visibilityState === 'visible' && document.hasFocus()
const seen = ref<Seen>()
/** What was at the top before scrolling down from there. */
let from = 0

const { settle, onScroll, go, note, place, forget } = usePlace(box, list, {
  newest,
  firstUnread: () => messages.value.find((m) => !isRead(m))?.id,
  moved(now, passed) {
    seen.value = now
    if (!now) return
    if (looking()) {
      const start = passed ? Math.min(from, now.first) : now.first
      const ids = messages.value.filter((m) => m.id >= start && m.id <= now.last && !isRead(m)).map((m) => m.id)
      if (ids.length) {
        reading.read(ids)
        history.flag(new Set(ids), 'read', true)
      }
      from = now.first
    }
    fill()
  },
})

/** Loads more before someone gets to an end. */
function fill() {
  const e = box.value
  if (!e || status.value !== 'ready') return
  if (e.scrollTop < e.clientHeight * 1.5) void history.more('older')
  if (e.scrollHeight - e.scrollTop - e.clientHeight < e.clientHeight * 1.5) void history.more('newer')
}
watch(messages, settle, { flush: 'post' })
watch(busy, (now) => !now && fill(), { flush: 'post' })
// The first message of an empty conversation.
watch(empty, (now, before) => before && !now && status.value === 'ready' && go(), { flush: 'post' })

async function open(anchor: number | 'first_unread' | 'newest') {
  forget()
  missing.value = false
  const found = await history.open(anchor)
  if (found === undefined) return
  const target = anchor === 'newest' ? undefined : typeof anchor === 'number' ? anchor : firstUnread.value
  await go(target)
  fill()
}

// The server says no in the same way to a channel that doesn't exist.
async function start() {
  const now = view.value
  const mine = key.value
  const person = live.me
  history.reset()
  missing.value = false
  if (!now) return void (missing.value = true)
  if (now.kind === 'channel' && !live.channels.has(now.channel)) {
    missing.value = true
    try {
      const { stream } = await zulip('get', '/streams/{stream_id}', { path: { stream_id: now.channel } })
      if (mine !== key.value || person !== live.me) return
      // An event may have brought it meanwhile, and knows more.
      if (!live.channels.has(now.channel)) live.channels.set(now.channel, live.channelOf(stream as unknown as RawChannel))
    } catch (error) {
      if (mine !== key.value) return
      missing.value = error instanceof ZulipError
      if (!missing.value) status.value = 'failed'
      return
    }
    if (mine !== key.value) return
  }
  await open(at.value!.near ?? 'first_unread')
}
// Keep the current window until the merged topic comes back around the same message.
let following: View | undefined
function reloadWindow() {
  const anchor = place() ?? messages.value[0]?.id
  if (anchor && status.value === 'ready') void history.refresh(anchor)
  else void open(at.value?.near ?? 'first_unread')
}
watch([key, () => at.value?.near, () => live.ready], ([now, near, ready], [before, , was]) => {
  if (!ready) return
  const followed = following && JSON.stringify(following) === now
  following = undefined
  if (followed && channel.value) return reloadWindow()
  if (was && now === before && near !== undefined && messages.value.some((m) => m.id === near && belongs(m, view.value!, live.me))) return void go(near)
  void start()
}, { immediate: true })
watch(key, async () => {
  await nextTick()
  if (!document.activeElement?.closest('[data-writing], header button')) heading.value?.focus({ preventScroll: true })
})

function moved(move: NonNullable<ReturnType<typeof moveOf>>) {
  const here = following ?? view.value
  if (here?.kind !== 'channel') return
  const { from, old, channel, topic, ids, all, time } = move
  // What the dialog says about it is no longer so.
  if (moving.value && ids.includes(moving.value.message.id)) moving.value = undefined
  const name = live.channels.get(channel)?.name ?? ''
  const follow = all && here.channel === from && here.topic?.toLowerCase() === old.toLowerCase()
  const inside = here.channel === channel && (here.topic === undefined || here.topic.toLowerCase() === topic.toLowerCase())
  if (!follow && !inside) {
    if (here.channel !== from || (here.topic !== undefined && here.topic.toLowerCase() !== old.toLowerCase())) return
    const anchor = place() ?? messages.value[0]?.id
    history.remove(new Set(ids))
    if (anchor && empty.value && (!oldest.value || !newest.value)) void history.refresh(anchor)
    return
  }
  history.move(new Set(ids), channel, name, topic, time)
  if (follow) {
    const to = { kind: 'channel' as const, channel, topic }
    writing.follow(here, to)
    following = to
    void router.replace(addressOf(to, { name, near: at.value?.near }))
  } else {
    const known = new Set(messages.value.map((m) => m.id))
    if (!following && ids.some((id) => !known.has(id))) reloadWindow()
  }
}

// New messages for screen readers, not more often than every ten seconds.
const arrived = useCollected<Message>((collected) => {
  const all = collected.filter((m) => !live.isHidden(m))
  if (!looking() || !all.length) return // the person went elsewhere while these were collected
  const one = all[0]!
  const from = whole.value ? `${one.sender_full_name}, ${topicName(one.subject)}` : one.sender_full_name
  void announce(all.length === 1 ? `${from}: ${messageText(one, t('notifications.file'))}` : t('messages.arrived', { n: all.length }))
})
watch(key, arrived.stop)
onBeforeUnmount(arrived.stop)

live.listen({
  event(event) {
    if (event.type === 'message') {
      const message = { ...(event.message as Message), flags: event.flags as string[] }
      if (view.value && belongs(message, view.value, live.me)) {
        history.arrive(message, !looking(), seen.value?.first)
        if (looking() && message.sender_id !== live.me && !isRead(message)) arrived.add(message)
      }
    } else if (event.type === 'reaction') {
      const { user_id, emoji_name, emoji_code, reaction_type } = event as unknown as Reaction
      history.react(event.message_id as number, { user_id, emoji_name, emoji_code, reaction_type }, event.op === 'add')
    } else if (event.type === 'submessage') {
      const { submessage_id: id, message_id, sender_id, msg_type, content } = event as unknown as Submessage & { submessage_id: number }
      history.submit({ id, message_id, sender_id, msg_type, content })
    } else if (event.type === 'update_message' && event.rendering_only) {
      history.redraw(event.message_id as number, event.rendered_content as string)
    } else if (event.type === 'update_message') {
      const move = moveOf(event)
      if (move) moved(move)
      if (typeof event.rendered_content === 'string') history.edit(event.message_id as number, event.rendered_content, event.flags as string[], event.edit_timestamp as number, event.whisperwell_parts as Message['whisperwell_parts'])
    } else if (event.type === 'delete_message') {
      const ids = deletedIn(event)
      if (moving.value && ids.includes(moving.value.message.id)) moving.value = undefined
      const focused = Number(document.activeElement?.closest<HTMLElement>('[data-message]')?.dataset.message)
      if (ids.includes(doomed.value ?? 0) || ids.includes(focused)) {
        // Reading goes on at the next message, or the one before.
        const from = messages.value.findIndex((m) => ids.includes(m.id))
        goOnAt = from < 0 ? undefined : (messages.value.slice(from).find((m) => !ids.includes(m.id)) ?? messages.value[from - 1])?.id
        void goOn()
      }
      history.remove(new Set(ids))
      for (const id of ids) delete writing.edits[id]
      if (ids.includes(doomed.value ?? 0)) doomed.value = undefined
    } else if (event.type === 'update_message_flags') {
      history.flag(event.all ? 'all' : new Set(event.messages as number[]), event.flag as string, event.op === 'add')
    }
  },
  restarted() {
    const id = place()
    if (id === undefined || status.value !== 'ready') return void start()
    void history.refresh(id)
  },
})

const back = () => note(false)
function hidden() {
  if (document.visibilityState === 'hidden') void reading.flush()
}
onMounted(() => {
  addEventListener('focus', back)
  document.addEventListener('visibilitychange', hidden)
})
onBeforeUnmount(() => {
  removeEventListener('focus', back)
  document.removeEventListener('visibilitychange', hidden)
  reading.stop()
})

const { topicName, peopleName } = useNames()
/** The one person that this conversation is with. */
const other = computed(() => (view.value?.kind === 'direct' && view.value.people.length === 1 ? view.value.people[0] : undefined))
const title = computed(() => {
  if (missing.value || !view.value) return t('messages.title')
  if (view.value.kind === 'direct') return peopleName(others(view.value.people, live.me))
  return view.value.topic === undefined ? channel.value?.name ?? '' : topicName(view.value.topic)
})
const whole = computed(() => view.value?.kind === 'channel' && view.value.topic === undefined)
const topicAddress = (m: Message) => addressOf(viewOf(m, live.me), { name: channel.value?.name })
watch([title, locale], () => {
  if (live.ready) document.title = `${title.value} · Whisperwell`
}, { immediate: true, flush: 'post' })

// Following and muting the topic that is open.
const topic = computed(() => (view.value?.kind === 'channel' && view.value.topic !== undefined && !missing.value ? { channel: view.value.channel, name: view.value.topic } : undefined))
const policy = computed(() => (topic.value ? live.policyOf(topic.value.channel, topic.value.name) : policies.usual))
const policyOptions = computed(() => [
  { value: '0', label: t('topic.usual') },
  { value: '3', label: t('topic.follow') },
  ...(channel.value?.muted || policy.value === policies.unmuted ? [{ value: '2', label: t('topic.unmute') }] : []),
  { value: '1', label: t('topic.mute') },
])
const policyFailed = ref(false)
watch(key, () => (policyFailed.value = false))
async function setPolicy(value: string) {
  policyFailed.value = false
  const { channel, name } = topic.value!
  try {
    await zulip('post', '/user_topics', { values: { stream_id: channel, topic: name, visibility_policy: Number(value) as Policy } })
    live.setPolicy(channel, name, Number(value) as Policy)
  } catch {
    policyFailed.value = true
  }
}

const below = computed(() => (seen.value ? messages.value.filter((m) => m.id > seen.value!.last && !isRead(m)).length : 0))
const farUp = ref(false)
function scrolled() {
  onScroll()
  const e = box.value!
  farUp.value = e.scrollHeight - e.scrollTop - e.clientHeight > e.clientHeight
}
const toEnd = () => (newest.value ? go() : open('newest'))

// Writing.
const writing = useWritingStore()
const compose = useTemplateRef('compose')
/** What is on its way to this view. The server's own order comes with the message. */
const onTheWay = computed(() => writing.sending.filter((one) => {
  const now = view.value
  if (!now) return false
  if (now.kind === 'channel' && now.topic === undefined) return one.view.kind === 'channel' && one.view.channel === now.channel
  return placeOf(one.view, live.me) === placeOf(now, live.me)
}))
const nothing = computed(() => empty.value && !onTheWay.value.length)
watch(() => onTheWay.value.length, (now, before) => now > before && newest.value && go(), { flush: 'post' })
const actionProblem = ref<'error.connection' | 'message.copyFailed' | 'move.denied'>()
watch(key, () => (actionProblem.value = undefined))
// Reminders.
const remembering = ref<number>()
const choosingTime = ref(false)
const reminded = ref<number>()
watch(key, () => (reminded.value = undefined))
function askWhen(m: Message) {
  remembering.value = m.id
  reminded.value = undefined
  choosingTime.value = true
}
async function remind(at: number, note: string) {
  const mine = key.value
  try {
    await zulip('post', '/reminders', { values: { message_id: remembering.value!, scheduled_delivery_timestamp: at, note } })
  } catch (error) {
    return error instanceof ZulipError && error.status < 500 && error.status !== 401 ? error.message : t('error.connection')
  }
  if (mine === key.value) reminded.value = at
}
async function quote(m: Message) {
  actionProblem.value = undefined
  const mine = key.value
  try {
    const { message } = await zulip('get', '/messages/{message_id}', { path: { message_id: m.id }, values: { apply_markdown: false, allow_empty_topic_name: true } })
    if (mine !== key.value) return
    const source = (message as unknown as Message).content
    const name = live.people.get(m.sender_id) || m.sender_full_name
    const unique = [...live.people.values()].filter((n) => n.toLowerCase() === name.toLowerCase()).length === 1
    const link = `${location.origin}/${hashOf(viewOf(m, live.me), m.id, channel.value?.name)}`
    const fence = fenceFor(source)
    await compose.value?.quote(`${t('message.wrote', { name: personText(name, m.sender_id, unique, true), link })}\n${fence}quote\n${source}\n${fence}\n`, m.stream_id ? m.subject : undefined)
  } catch {
    if (mine === key.value) actionProblem.value = 'error.connection'
  }
}
async function copy(m: Message) {
  actionProblem.value = undefined
  try {
    await navigator.clipboard.writeText(location.origin + addressOf(viewOf(m, live.me), { near: m.id, name: channel.value?.name }))
  } catch {
    actionProblem.value = 'message.copyFailed' // browsers want https for it
  }
}
// Changing and deleting one's own messages, for as long as it is allowed.
const now = ref(Date.now())
const clock = setInterval(() => (now.value = Date.now()), 15_000)
onBeforeUnmount(() => clearInterval(clock))
const moving = ref<{ message: Message; whole: boolean }>()
watch(key, () => (moving.value = undefined))
const last = computed(() => topic.value && messages.value.at(-1))
const rights = computed(() => last.value && moveRights(live, last.value, now.value))
const resolved = computed(() => last.value?.subject.startsWith('✔ '))
const resolving = ref(false)
async function resolve() {
  const m = last.value
  if (!m || resolving.value) return
  resolving.value = true
  actionProblem.value = undefined
  try {
    await zulip('patch', '/messages/{message_id}', { path: { message_id: m.id }, values: {
      topic: resolved.value ? m.subject.slice(2) : '✔ ' + m.subject, propagate_mode: 'change_all',
    } })
  } catch (error) {
    actionProblem.value = error instanceof ZulipError && error.status < 500 && error.status !== 429 ? 'move.denied' : 'error.connection'
  } finally {
    resolving.value = false
  }
}
async function edit(m: Message) {
  if (writing.edits[m.id]) return
  actionProblem.value = undefined
  const mine = key.value
  const person = live.me
  try {
    const { message } = await zulip('get', '/messages/{message_id}', { path: { message_id: m.id }, values: { apply_markdown: false, allow_empty_topic_name: true } })
    if (mine !== key.value || person !== live.me || writing.edits[m.id]) return
    const before = (message as unknown as Message).content
    writing.edits[m.id] = { before, text: before }
  } catch {
    if (mine === key.value) actionProblem.value = 'error.connection'
  }
}
function editLast() {
  const last = messages.value.findLast((m) => m.sender_id === live.me)
  if (newest.value && last && mayEdit(live, last, Date.now())) void edit(last)
}
/** The message that someone is asked about before it goes. */
const doomed = ref<number>()
const doomedTopic = ref<{ channel: number; topic: string }>()
/** Where reading goes on after a deletion. */
let goOnAt: number | undefined
/** The answer and the event both ask for this, in any order. */
async function goOn() {
  await nextTick()
  requestAnimationFrame(() => {
    if (document.activeElement !== document.body) return
    const element = elementOf(goOnAt)
    if (element) choose(element)
    else box.value?.focus({ preventScroll: true })
  })
}
const deleting = ref(false)
const deleteProblem = ref<'error.connection' | 'message.notDeleted'>()
function askToDelete(m: Message) {
  deleteProblem.value = undefined
  doomed.value = m.id
}
watch(key, () => (doomed.value = doomedTopic.value = undefined))
const topicOptions = computed(() => [
  ...(rights.value?.move ? [{ value: 'move' as const, label: t('move.topic') }] : []),
  ...(topic.value && (live.role ?? 600) <= 200 && !channel.value?.archived ? [{ value: 'delete' as const, label: t('topic.delete') }] : []),
])
function chooseForTopic(what: 'move' | 'delete') {
  const message = last.value
  if (!message) return
  if (what === 'move') moving.value = { message, whole: true }
  else doomedTopic.value = { channel: message.stream_id!, topic: message.subject }
}
async function remove() {
  const id = doomed.value
  if (!id || deleting.value) return
  deleting.value = true
  goOnAt = undefined
  deleteProblem.value = undefined
  try {
    await zulip('delete', '/messages/{message_id}', { path: { message_id: id } })
    if (doomed.value === id) doomed.value = undefined
    await goOn()
  } catch (error) {
    if (doomed.value === id) deleteProblem.value = error instanceof ZulipError && error.status < 500 && error.status !== 429 ? 'message.notDeleted' : 'error.connection'
  } finally {
    deleting.value = false
  }
}

// Reactions. The event shows them, here and for everyone else.
const picking = ref(false)
let picked = 0
function openPicker(m: Message) {
  picked = m.id
  picking.value = true
}
watch(key, () => { picking.value = false }) // its message is gone
const underWay = new Set<string>()
async function react(id: number, emoji: Pick<Reaction, 'emoji_name' | 'emoji_code' | 'reaction_type'>, only?: 'add') {
  const m = messages.value.find((one) => one.id === id)
  const mine = m?.reactions?.some((r) => r.user_id === live.me && sameEmoji(r, emoji))
  const one = `${id} ${emoji.reaction_type} ${emoji.emoji_code}`
  if (!m || underWay.has(one) || (only && mine)) return
  underWay.add(one)
  actionProblem.value = undefined
  const { emoji_name, emoji_code, reaction_type } = emoji
  const now = key.value
  try {
    await zulip(mine ? 'delete' : 'post', '/messages/{message_id}/reactions', { path: { message_id: id }, values: { emoji_name, emoji_code, reaction_type } })
    void askAgain(id)
  } catch (error) {
    // Another window was faster.
    const done = error instanceof ZulipError && ['REACTION_ALREADY_EXISTS', 'REACTION_DOES_NOT_EXIST'].includes(error.code)
    if (!done && now === key.value) actionProblem.value = 'error.connection'
  } finally {
    underWay.delete(one)
  }
}
/** Someone who reads a channel without being in it gets no events of it. If this fails, the next change or visit shows it. */
let asked = 0
const lastAsked = new Map<number, number>()
async function askAgain(id: number) {
  if (!channel.value || channel.value.subscribed) return
  const mine = ++asked
  lastAsked.set(id, mine)
  try {
    const { message } = await zulip('get', '/messages/{message_id}', { path: { message_id: id } })
    // Of two answers the one that was asked for last counts, whichever comes first.
    if (lastAsked.get(id) === mine) history.answers(id, message as unknown as Message)
  } catch { /* the change itself was saved */ }
}
const pickReaction = (e: Emoji) => react(picked, { emoji_name: e.name, emoji_code: e.code, reaction_type: e.picture ? 'realm_emoji' : 'unicode_emoji' }, 'add')

// With the keyboard, the chosen message is the one with the focus.
const elementOf = (id?: number) => (id ? list.value?.querySelector<HTMLElement>(`[data-message="${id}"]`) : undefined)
const chosenElement = () => {
  const element = document.activeElement?.closest<HTMLElement>('[data-message]')
  return element && list.value?.contains(element) ? element : undefined
}
let lastChosen = 0
function choose(element: HTMLElement) {
  lastChosen = Number(element.dataset.message)
  element.focus({ preventScroll: true })
  const frame = box.value!.getBoundingClientRect()
  const { top, bottom } = element.getBoundingClientRect()
  const room = whole.value ? 48 : 8 // below the topic that stays at the top
  if (top < frame.top + room) box.value!.scrollTop += top - frame.top - room
  else if (bottom > frame.bottom - 8) box.value!.scrollTop += Math.min(bottom - frame.bottom + 8, top - frame.top - room)
}
/** Where reading begins: at the message that the address names, at what is new, or at the end of what is on the screen. */
function begin() {
  const now = seen.value
  if (!now) return
  const id = [at.value?.near, firstUnread.value].find((one) => one && one >= now.first && one <= now.last)
  return elementOf(id ?? (now.last || now.first))
}
function step(forward: boolean) {
  if (status.value !== 'ready' || !box.value) return false
  const now = chosenElement()
  if (!now) {
    const first = begin()
    return first ? choose(first) : false
  }
  // A message that is longer than the window is read to its end first.
  const frame = box.value.getBoundingClientRect()
  const { top, bottom } = now.getBoundingClientRect()
  const page = frame.height * 0.8
  if (forward && bottom > frame.bottom + 1) return void (box.value.scrollTop += Math.min(page, bottom - frame.bottom + 8))
  if (!forward && top < frame.top - 1) return void (box.value.scrollTop -= Math.min(page, frame.top - top + 48))
  const all = [...list.value!.querySelectorAll<HTMLElement>('[data-message]')]
  const next = all[all.indexOf(now) + (forward ? 1 : -1)]
  if (next) choose(next)
}
/** For keys that need a chosen message. */
const withChosen = (use: (m: Message) => unknown) => () => {
  const id = Number(chosenElement()?.dataset.message)
  const m = messages.value.find((one) => one.id === id)
  return m && !writing.edits[id] ? use(m) : false
}
function leaveWriting() {
  const element = elementOf(lastChosen) ?? begin()
  if (element) choose(element)
  else (box.value?.checkVisibility() ? box.value : heading.value)?.focus()
}
watch(key, () => (lastChosen = 0))
useShortcuts({
  next: () => step(true),
  previous: () => step(false),
  async newest() {
    await toEnd()
    const end = elementOf(messages.value.at(-1)?.id)
    if (end) choose(end)
  },
  write() {
    if (!compose.value?.can) return false
    const id = Number(chosenElement()?.dataset.message)
    void compose.value.write(whole.value ? messages.value.find((m) => m.id === id)?.subject : undefined)
  },
  quote: withChosen((m) => (compose.value?.can && !live.isHidden(m) ? void quote(m) : false)),
  react: withChosen(openPicker),
  thumb: withChosen((m) => void react(m.id, { emoji_name: '+1', emoji_code: '1f44d', reaction_type: 'unicode_emoji' })),
  edit: withChosen((m) => (mayEdit(live, m, Date.now()) ? void edit(m) : false)),
  move: withChosen((m) => (moveRights(live, m, Date.now()).move ? void (moving.value = { message: m, whole: false }) : false)),
  menu: () => {
    const button = chosenElement()?.querySelector<HTMLElement>('[aria-haspopup=menu]')
    return button ? button.click() : false
  },
  place() {
    const here = view.value
    if (here?.kind !== 'channel') return false
    const id = Number(chosenElement()?.dataset.message)
    const m = messages.value.find((one) => one.id === id)
    if (whole.value && !m) return false
    void router.push(addressOf(whole.value ? viewOf(m!, live.me) : { kind: 'channel', channel: here.channel }, { name: channel.value?.name, near: m?.id }))
  },
  async mute() {
    // What is known before the state comes would be overwritten by it.
    if (!topic.value || !live.ready) return
    const muted = policy.value === policies.muted
    await setPolicy(muted ? '0' : '1')
    if (!policyFailed.value) void announce(t(muted ? 'keys.unmuted' : 'keys.muted'))
  },
})
const dragging = ref(false)
function drop(event: DragEvent) {
  dragging.value = false
  const files = [...event.dataTransfer?.files ?? []]
  if (files.length) compose.value?.add(files)
}
const hasFiles = (event: DragEvent) => !!compose.value?.can && !!event.dataTransfer?.types.includes('Files')
function dragOver(event: DragEvent) {
  if (!hasFiles(event)) return
  event.preventDefault()
  dragging.value = true
}
const again = () => {
  history.retry()
  fill()
}
</script>

<template>
  <section class="relative flex min-h-0 grow flex-col" @dragover="dragOver" @dragleave.self="dragging = false" @drop="hasFiles($event) && ($event.preventDefault(), drop($event))">
    <p v-if="dragging" class="pointer-events-none absolute inset-2 z-20 grid place-items-center rounded border-4 border-dashed border-accent bg-bg text-lg font-bold">{{ t('compose.drop') }}</p>
    <header class="flex items-center gap-2 border-b border-hair px-4 py-2 sm:px-6">
      <div class="min-w-0 grow">
      <RouterLink v-if="channel && !whole && !missing" :to="addressOf({ kind: 'channel', channel: channel.id }, { name: channel.name })" class="inline-flex min-h-6 text-sm text-muted hover:underline"><bdi>{{ channel.name }}</bdi></RouterLink>
      <h1 ref="heading" tabindex="-1" class="truncate text-lg normal-case tracking-normal"><NameButton v-if="other && !live.serverBots.has(other)" class="truncate" @click="shownPerson = other"><bdi>{{ title }}</bdi></NameButton><bdi v-else>{{ title }}</bdi><PersonOnline v-if="other" :id="other" class="ms-2" /></h1>
      <PersonStatus v-if="other" :id="other" full />
      </div>
      <IconButton v-if="rights?.resolve" icon="check" :label="t(resolved ? 'move.unresolve' : 'move.resolve')" :disabled="resolving" @click="resolve" />
      <ChoiceMenu v-if="last && topicOptions.length" icon="more" :label="t('move.options')" :options="topicOptions" @choose="chooseForTopic" />
      <ChoiceMenu v-if="topic && live.ready" icon="bell" :label="t('topic.menu')" :options="policyOptions" :model-value="String(policy)" @update:model-value="setPolicy" />
    </header>
    <p v-if="policyFailed" role="alert" class="px-4 py-2 font-bold text-accent sm:px-6">{{ t('error.connection') }}</p>
    <div v-if="missing && live.ready" class="p-4 sm:p-6"><EmptyState :title="t('messages.missing')" /></div>
    <LoadingSpinner v-else-if="status === 'loading'" class="px-4 sm:px-6" />
    <div v-else-if="status === 'failed'" class="p-4 sm:p-6"><EmptyState :title="t('error.title')" :text="t('error.text')"><AppButton @click="start">{{ t('error.retry') }}</AppButton></EmptyState></div>
    <div v-else-if="nothing" class="grow overflow-y-auto p-4 sm:p-6"><EmptyState quiet :title="t('messages.empty')" /></div>
    <div v-show="status === 'ready' && !missing && !nothing" class="relative min-h-0 grow">
      <div ref="box" role="region" tabindex="0" :aria-label="title" class="absolute inset-0 overflow-y-auto [overflow-anchor:none] focus-visible:-outline-offset-3" @scroll.passive="scrolled">
        <div ref="list" class="pb-4">
          <p v-if="oldest" class="px-4 pt-4 text-muted sm:px-6">{{ t('messages.start') }}</p>
          <template v-for="row in rows" :key="row.message.id">
            <h2 v-if="row.place && whole" class="sticky top-0 z-1 mt-3 truncate border-y border-hair bg-tag px-4 text-base normal-case tracking-normal sm:px-6"><RouterLink :to="topicAddress(row.message)" class="inline-flex min-h-9 max-w-full items-center hover:underline"><bdi class="truncate">{{ topicName(row.message.subject) }}</bdi></RouterLink></h2>
            <p v-if="row.day" class="mt-3 text-center text-sm text-muted">{{ formatDate(row.message.timestamp) }}</p>
            <p v-if="row.line" class="mx-4 mt-3 border-t-2 border-accent pt-1 text-sm font-bold text-accent sm:mx-6">{{ t('messages.new') }}</p>
            <MessageRow :row="row" :chosen="row.message.id === at?.near" :quotable="compose?.can" :movable="moveRights(live, row.message, now).move" @move="moving = { message: row.message, whole: false }" :editable="mayEdit(live, row.message, now)" :deletable="mayDelete(live, row.message, now)" @edit="edit(row.message)" @remove="askToDelete(row.message)" @quote="quote(row.message)" @copy="copy(row.message)" @remind="askWhen(row.message)" @pick="openPicker(row.message)" @changed="askAgain(row.message.id)" @react="react(row.message.id, $event)" />
          </template>
          <template v-if="newest"><SendingRow v-for="one in onTheWay" :key="one.local" :one="one" /></template>
        </div>
      </div>
      <div class="absolute inset-x-0 bottom-3 grid justify-items-center gap-2 px-4">
        <AppButton v-if="stuck" @click="again">{{ t('messages.more') }}</AppButton>
        <AppButton v-if="below || farUp || !newest" @click="toEnd">{{ below && newest ? t('messages.below', below) : t('messages.toNewest') }}</AppButton>
      </div>
    </div>
    <p v-if="!live.connected" role="status" class="border-t border-hair px-4 py-2 text-muted sm:px-6">{{ t('messages.offline') }}</p>
    <p v-if="actionProblem" role="alert" class="px-4 py-2 font-bold text-accent sm:px-6">{{ t(actionProblem) }}</p>
    <div role="status"><p v-if="reminded" class="px-4 py-2 text-sm sm:px-6">{{ t('reminder.done', { time: formatSoon(reminded) }) }} <RouterLink to="/scheduled" class="underline">{{ t('reminder.title') }}</RouterLink></p></div>
    <NoteLine v-if="view && live.ready && !missing" :view="view" />
    <TypingLine v-if="view && live.ready && !missing" :view="view" />
    <ComposeBox v-if="view && live.ready && !missing && status !== 'failed'" ref="compose" :view="view" :title="title" @sent="toEnd" @last="editLast" @leave="leaveWriting" />
    <AppDialog :open="doomed !== undefined" :title="t('message.deleteTitle')" @update:open="doomed = undefined">
      <p>{{ t('message.deleteText') }}</p>
      <p v-if="deleteProblem" role="alert" class="mt-3 font-bold text-accent">{{ t(deleteProblem) }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :disabled="deleting" @click="remove">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
    <ScheduleDialog v-model:open="choosingTime" reminder :save="remind" />
    <DeleteTopicDialog v-if="doomedTopic" v-bind="doomedTopic" :empty="!last" @close="doomedTopic = undefined" />
    <MoveDialog v-if="moving" :message="moving.message" :whole="moving.whole" :now="now" @close="moving = undefined" />
    <EmojiDialog v-model:open="picking" @pick="pickReaction" />
  </section>
</template>
