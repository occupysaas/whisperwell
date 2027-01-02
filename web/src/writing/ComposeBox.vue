<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { zulip, ZulipError } from '../api/zulip'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { tellTyping } from '../live/typing'
import { others, type View } from '../messages/addresses'
import MessageContent from '../messages/MessageContent.vue'
import { pollText } from '../messages/poll'
import PollDialog from '../messages/PollDialog.vue'
import { useNames } from '../navigation/names'
import { allows } from '../people/groups'
import { roles } from '../people/roles'
import { scheduledOf, usualTimes, type RawScheduled } from '../scheduled/scheduled'
import ScheduleDialog from '../scheduled/ScheduleDialog.vue'
import AppButton from '../ui/AppButton.vue'
import CheckBox from '../ui/CheckBox.vue'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import ComboInput from '../ui/ComboInput.vue'
import FileButton from '../ui/FileButton.vue'
import FormField from '../ui/FormField.vue'
import IconButton from '../ui/IconButton.vue'
import WritingArea from '../ui/WritingArea.vue'
import { placeOf } from './drafts'
import { code, inFence, lines, link, paragraph, tidy, wrap, type Edit } from './edit'
import type { Emoji } from './emoji'
import EmojiDialog from './EmojiDialog.vue'
import { useSuggestions } from './suggestions'
import { useWritingStore } from './writing'

const props = defineProps<{ view: View; title: string }>()
const emit = defineEmits<{ sent: []; last: []; leave: [] }>()
const { t } = useI18n()
const live = useLiveStore()
const writing = useWritingStore()
const { topicName, topicMeant } = useNames()
const area = useTemplateRef('area')
const form = useTemplateRef<HTMLElement>('form')

const place = computed(() => placeOf(props.view, live.me))
const draft = computed(() => writing.drafts[place.value])
const text = computed({ get: () => draft.value?.text ?? '', set: (text) => { writing.write(place.value, { text, ...(props.view.kind === 'channel' && { name: props.view.topic }) }); sayTyping() } })
const channel = computed(() => (props.view.kind === 'channel' ? live.channels.get(props.view.channel) : undefined))

// Why someone can't write here. The server checks it again.
const reason = computed(() => {
  if (props.view.kind === 'direct') {
    const them = others(props.view.people, live.me)
    return them.every((id) => live.active.has(id)) ? undefined : 'compose.inactive'
  }
  const c = channel.value
  if (!c) return 'messages.missing'
  if (c.archived) return 'compose.archived'
  if (!c.subscribed) return 'compose.notIn'
  return c.send === undefined || !live.groups.length || allows(live.groups, c.send, live.me) ? undefined : 'compose.notAllowed'
})
const joining = ref(false)
const joinFailed = ref(false)
async function join() {
  joining.value = true
  joinFailed.value = false
  try {
    await zulip('post', '/users/me/subscriptions', { values: { subscriptions: [{ name: channel.value!.name }] } })
  } catch {
    joinFailed.value = true
  } finally {
    joining.value = false
  }
}

// The topic, in the view of a whole channel.
const policy = computed(() => channel.value?.topics)
const asksTopic = computed(() => props.view.kind === 'channel' && props.view.topic === undefined && policy.value !== 'empty_topic_only')
const topic = computed({ get: () => draft.value?.topic ?? '', set: (topic) => writing.write(place.value, { topic }) })
const topics = computed(() => [...live.topics.get(channel.value?.id ?? 0)?.values() ?? []].sort((a, b) => b.last - a.last).map((one) => topicName(one.name)).filter((name) => topicMeant(name) || policy.value !== 'disable_empty_topic'))
const needsTopic = computed(() => policy.value === 'disable_empty_topic' && props.view.kind === 'channel' && !(props.view.topic ?? topicMeant(topic.value)))
const topicMissing = ref(false)
watch([topic, place], () => (topicMissing.value = false))

const { cursor, dismissed, token, suggestions, pick } = useSuggestions(text, area, () => props.view.kind === 'channel', true)

// Changes by buttons and keys.
const choosing = ref(false)
const formatting = ref(false)
const tools = [
  { icon: 'bold', label: 'compose.bold', keys: 'Control+B Meta+B', edit: (s: string, a: number, b: number) => wrap(s, a, b, '**') },
  { icon: 'italic', label: 'compose.italic', keys: 'Control+I Meta+I', edit: (s: string, a: number, b: number) => wrap(s, a, b, '*') },
  { icon: 'link', label: 'compose.link', keys: 'Control+Shift+L Meta+Shift+L', edit: link },
  { icon: 'list', label: 'compose.list', edit: (s: string, a: number, b: number) => lines(s, a, b, '- ') },
  { icon: 'quote', label: 'compose.quote', edit: (s: string, a: number, b: number) => lines(s, a, b, '> ') },
  { icon: 'code', label: 'compose.code', edit: code },
] as const
function change(edit: (text: string, start: number, end: number) => Edit) {
  const at = area.value?.selection()
  if (at) area.value!.apply(edit(text.value, at.start, at.end))
}
/** Where the cursor was when the list of emoji opened. */
let before: { start: number; end: number } | undefined
function openEmoji() {
  before = area.value?.selection()
  choosing.value = true
}
async function pickEmoji({ name }: Emoji) {
  await nextTick() // the dialog gives the focus back first
  const { start, end } = before ?? { start: text.value.length, end: text.value.length }
  const put = `:${name}: `
  area.value?.apply({ from: start, to: end, text: put, start: start + put.length, end: start + put.length })
}

function onKey(event: KeyboardEvent) {
  const command = (event.ctrlKey || event.metaKey) && !event.altKey
  if (event.key === 'Enter') {
    const plain = !event.shiftKey && !event.altKey && !command
    const touch = matchMedia('(pointer: coarse)').matches
    if (!command && (!plain || !writing.enterSends || touch || inFence(text.value, area.value!.selection().start))) return
    event.preventDefault()
    return void send()
  }
  if (event.key === 'ArrowUp' && !text.value && !command && !event.shiftKey && !event.altKey) {
    event.preventDefault()
    return emit('last')
  }
  if (!command) return
  const key = event.key.toLowerCase()
  const tool = event.shiftKey ? (key === 'l' ? tools[2] : undefined) : key === 'b' ? tools[0] : key === 'i' ? tools[1] : undefined
  if (!tool) return
  event.preventDefault()
  change(tool.edit)
}

// Files.
const uploads = computed(() => writing.uploads.filter((u) => u.place === place.value))
const waiting = computed(() => uploads.value.some((u) => !u.problem))
const add = (files: File[]) => writing.add(place.value, files)
const problems = { tooLarge: 'compose.tooLarge', full: 'compose.full', failed: 'compose.uploadFailed' } as const
const closeUploads = writing.open({ place: () => (reason.value ? '' : place.value), insert: (more) => change((s, start, end) => {
    const put = `${start && !/\s/.test(s[start - 1]!) ? ' ' : ''}${more} `
    return { from: start, to: end, text: put, start: start + put.length, end: start + put.length }
  }) })
onBeforeUnmount(closeUploads)

// What the server makes of the text.
const preview = ref<string>()
const previewFailed = ref(false)
let asked = 0
async function togglePreview() {
  const mine = ++asked
  previewFailed.value = false
  if (preview.value !== undefined) {
    preview.value = undefined
    await nextTick()
    return area.value?.focus()
  }
  try {
    const { rendered } = await zulip('post', '/messages/render', { values: { content: text.value } })
    if (mine === asked) preview.value = rendered ?? ''
  } catch (error) {
    if (mine === asked) previewFailed.value = !(error instanceof ZulipError && error.status === 401)
  }
}
watch([place, text], () => {
  asked++
  preview.value = undefined
  previewFailed.value = false
})
watch(place, () => {
  cursor.value = -1
  joinFailed.value = false
})

const length = computed(() => [...text.value.trim()].length)
const tooLong = computed(() => length.value > live.limits.text)
const planning = ref(false)
const ready = computed(() => length.value > 0 && !tooLong.value && !waiting.value && !planning.value)
const addressed = (to: View) => (to.kind === 'direct' ? { type: 'direct' as const, to: to.people } : { type: 'channel' as const, to: to.channel, topic: to.topic ?? '' })
const target = (): View => (props.view.kind === 'direct' ? { kind: 'direct', people: others(props.view.people, live.me) } : { kind: 'channel', channel: props.view.channel, topic: props.view.topic ?? topicMeant(topic.value) })

// Others see that someone is writing here, unless this person doesn't want it.
const typing = tellTyping<View>(() => live.typingTimes, (op, to) => {
  const here = to.kind === 'direct' ? { type: 'direct' as const, to: to.people.length ? to.people : [live.me] } : { type: 'channel' as const, stream_id: to.channel, topic: to.topic ?? '' }
  return zulip('post', '/typing', { values: { op, ...here }, keepalive: true })
})
function sayTyping() {
  const to = target()
  const wanted = live.settings[to.kind === 'direct' ? 'send_private_typing_notifications' : 'send_stream_typing_notifications'] !== false
  const alone = to.kind === 'direct' && to.people.every((id) => id === live.me)
  if (!text.value.trim() || !wanted || alone || needsTopic.value || reason.value) typing.stop()
  else typing.key(placeOf(to, live.me), to)
}
watch([place, () => placeOf(target(), live.me)], typing.stop)
window.addEventListener('pagehide', typing.stop)
onBeforeUnmount(() => {
  window.removeEventListener('pagehide', typing.stop)
  typing.stop()
})

function send() {
  if (!ready.value) return
  if (needsTopic.value) return void (topicMissing.value = true)
  for (const upload of uploads.value) upload.stop() // only those that failed are left
  typing.stop()
  writing.send(target(), place.value, text.value)
  cursor.value = -1
  emit('sent')
  void nextTick(() => area.value?.focus())
}

// Later. The menu always has the way to what is scheduled.
const router = useRouter()
const { formatSoon } = useDates()
const choosingTime = ref(false)
const planned = ref<number>()
const planFailed = ref<string>()
watch([place, text], () => {
  planFailed.value = undefined
  if (text.value) planned.value = undefined
})
watch(place, () => (planned.value = undefined))
// As of now, each time the menu opens: the box can stay open for days.
const times = () => usualTimes().map((at) => ({ value: String(at), label: formatSoon(at) }))
const opened = ref(0)
const laterOptions = computed(() => [...(opened.value >= 0 && ready.value ? [...times(), { value: 'other', label: t('schedule.other') }] : []), { value: 'list', label: t('schedule.title') }])
async function chooseLater(choice: string) {
  if (choice === 'list') return void router.push('/scheduled')
  if (needsTopic.value) return void (topicMissing.value = true)
  if (choice === 'other') return void (choosingTime.value = true)
  planFailed.value = await plan(Number(choice))
}
/** Says what went wrong. */
async function plan(at: number) {
  if (!ready.value) return t('error.connection')
  const [from, draftThen, to, person] = [place.value, { ...draft.value! }, target(), live.me]
  const content = tidy(draftThen.text)
  const before = new Set(live.scheduled.map((m) => m.id))
  planning.value = true
  try {
    await zulip('post', '/scheduled_messages', { values: { ...addressed(to), content, scheduled_delivery_timestamp: at, read_by_sender: true } })
  } catch (error) {
    if (error instanceof ZulipError && error.status < 500 && error.status !== 401) return `${t('compose.refused')} ${error.message}`
    // It may be there all the same. A second one would go out twice.
    const all = await zulip('get', '/scheduled_messages', {}).catch(() => undefined)
    const there = all?.scheduled_messages?.map((m) => scheduledOf(m as RawScheduled, person)).some((m) => !before.has(m.id) && m.text === content && m.at === at && placeOf(m.view, person) === placeOf(to, person))
    if (!there) return t('error.connection')
  } finally {
    planning.value = false
  }
  if (live.me !== person) return
  typing.stop()
  delete writing.refusals[from]
  // Only what was scheduled, and not something newer.
  const now = writing.drafts[from]
  if (now?.at === draftThen.at && now.text === draftThen.text && now.topic === draftThen.topic) {
    writing.write(from, { text: '' })
    writing.save()
  }
  if (place.value !== from) return
  await nextTick()
  planned.value = at
  area.value?.focus()
}

// A poll goes out from its dialog, so that a refused one stays there and a draft stays here.
const polling = ref(false)
function openPoll() {
  if (needsTopic.value) topicMissing.value = true
  else polling.value = true
}
async function sendPoll(question: string, options: string) {
  const content = pollText(question, options)
  const over = [...content].length - live.limits.text
  if (over > 0) return t('compose.tooLong', { n: over })
  const to = target()
  try {
    await zulip('post', '/messages', { values: { ...addressed(to), content, read_by_sender: true } })
  } catch (error) {
    return error instanceof ZulipError && error.status < 500 && error.status !== 401 ? `${t('compose.refused')} ${error.message}` : t('error.connection')
  }
  emit('sent')
}

watch([() => writing.focus, place, area], ([wanted]) => {
  if (wanted === undefined || wanted !== place.value || !area.value) return
  writing.focus = undefined
  area.value.focus()
}, { immediate: true, flush: 'post' })

/** Adds a paragraph where the cursor is, such as a quotation. */
async function quote(more: string, at?: string) {
  if (asksTopic.value && at !== undefined && !topic.value) topic.value = topicName(at)
  if (preview.value !== undefined) preview.value = undefined
  await nextTick()
  change((s, a, b) => paragraph(s, a, b, more))
}
/** Starts writing, in a message's topic if there is one to choose. */
async function write(at?: string) {
  if (asksTopic.value && at !== undefined) topic.value = topicName(at)
  if (preview.value !== undefined) preview.value = undefined
  await nextTick()
  if (asksTopic.value && !topic.value) form.value?.querySelector('input')?.focus()
  else area.value?.focus()
}
/** Escape goes back to the messages. A list or a dialog in here takes it first. */
function onEscape(event: KeyboardEvent) {
  if (event.defaultPrevented || event.isComposing || (event.target as Element).closest('dialog, [role=menu]')) return
  event.preventDefault()
  emit('leave')
}
defineExpose({ quote, write, add, can: computed(() => !reason.value) })
const guest = computed(() => live.role === roles.guest)
</script>

<template>
  <div v-if="reason" class="flex flex-wrap items-center gap-3 border-t border-hair px-4 py-3 sm:px-6">
    <p class="text-muted">{{ t(reason) }}</p>
    <AppButton v-if="reason === 'compose.notIn' && !guest" :disabled="joining" @click="join">{{ t('channels.join') }}</AppButton>
    <p v-if="joinFailed" role="alert" class="font-bold text-accent">{{ t('error.connection') }}</p>
  </div>
  <form v-else ref="form" data-writing class="shrink-0 border-t border-hair px-4 pt-3 pb-2 sm:px-6" :aria-label="t('compose.to', { name: title })" @submit.prevent @keydown.esc="onEscape">
    <p v-if="writing.refusals[place]" role="alert" class="mb-2 font-bold text-accent">{{ t('compose.refused') }} <bdi>{{ writing.refusals[place] }}</bdi></p>
    <FormField v-if="asksTopic" :label="t('compose.topic')"  class="mb-2" :error="topicMissing ? t('compose.needsTopic') : undefined"><ComboInput v-model="topic" :options="topics" :most="60" @enter="area?.focus()" /></FormField>
    <ul v-if="uploads.length" class="mb-2 grid gap-1">
      <li v-for="u in uploads" :key="u.key" class="flex items-center gap-2 text-sm">
        <bdi class="min-w-0 truncate">{{ u.name }}</bdi>
        <span v-if="u.problem" role="alert" class="font-bold text-accent">{{ t(problems[u.problem], { size: live.limits.file }) }}</span>
        <progress v-else :value="u.percent" max="100" :aria-label="u.name" class="w-24 accent-accent" />
        <IconButton icon="close" :label="t(u.problem ? 'compose.dismiss' : 'compose.stop', { name: u.name })" class="ms-auto" @click="u.stop()" />
      </li>
    </ul>
    <div v-if="preview !== undefined" role="region" tabindex="0" :aria-label="t('compose.preview')" class="max-h-[40dvh] min-h-11 overflow-y-auto rounded border border-hair px-3 py-2"><MessageContent :html="preview" :me="live.me" /></div>
    <WritingArea v-show="preview === undefined" ref="area" v-model="text" :label="t('compose.to', { name: title })" :suggestions="suggestions" :count="suggestions.length ? t('compose.found', { n: suggestions.length }) : ''" @pick="pick" @dismiss="dismissed = token?.from" @cursor="cursor = $event" @key="onKey" @files="add" />
    <p v-if="tooLong" role="alert" class="mt-1 text-sm font-bold text-accent">{{ t('compose.tooLong', { n: length - live.limits.text }) }}</p>
    <p v-if="previewFailed" role="alert" class="mt-1 text-sm font-bold text-accent">{{ t('error.connection') }}</p>
    <p v-if="planFailed" role="alert" class="mt-1 text-sm font-bold wrap-anywhere text-accent">{{ planFailed }}</p>
    <div role="status"><p v-if="planned" class="mt-1 text-sm">{{ t('schedule.done', { time: formatSoon(planned) }) }} <RouterLink to="/scheduled" class="underline">{{ t('schedule.title') }}</RouterLink></p></div>
    <div class="mt-1 flex flex-wrap items-center gap-x-1">
      <IconButton class="sm:hidden" icon="format" :label="t('compose.format')" :aria-expanded="formatting" @click="formatting = !formatting" />
      <div role="group" :aria-label="t('compose.format')" class="flex-wrap max-sm:order-last max-sm:w-full sm:flex" :class="formatting ? 'flex' : 'hidden'">
        <IconButton v-for="tool in tools" :key="tool.icon" :icon="tool.icon" :label="t(tool.label)" :aria-keyshortcuts="'keys' in tool ? tool.keys : undefined" :disabled="preview !== undefined" @mousedown.prevent @click="change(tool.edit)" />
      </div>
      <IconButton icon="smile" :label="t('compose.emoji')" :disabled="preview !== undefined" @click="openEmoji" />
      <FileButton :label="t('compose.files')" @files="add" />
      <IconButton icon="poll" :label="t('poll.new')" @click="openPoll" />
      <IconButton icon="eye" :label="t('compose.preview')" :aria-pressed="preview !== undefined" :disabled="!length" @click="togglePreview" />
      <div class="ms-auto flex items-center gap-3">
        <div class="pointer-coarse:hidden max-sm:hidden"><CheckBox :model-value="writing.enterSends" :label="t('compose.enterSends')" @update:model-value="writing.setEnterSends" /></div>
        <div class="flex gap-1" @click.capture="opened++">
          <AppButton variant="primary" :disabled="!ready" @click="send">{{ t('compose.send') }}</AppButton>
          <ChoiceMenu icon="clock" :label="t('schedule.menu')" :options="laterOptions" @choose="chooseLater" />
        </div>
      </div>
    </div>
    <EmojiDialog v-model:open="choosing" @pick="pickEmoji" />
  </form>
  <ScheduleDialog v-model:open="choosingTime" :save="plan" />
  <PollDialog v-model:open="polling" kind="new" :save="sendPoll" />
</template>
