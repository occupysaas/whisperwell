<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { collator, lower } from '../i18n'
import { useLiveStore } from '../live/live'
import { others, type View } from '../messages/addresses'
import MessageContent from '../messages/MessageContent.vue'
import { byName } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import { allows, groupName, useful, type Value } from '../people/groups'
import { roles } from '../people/roles'
import AppButton from '../ui/AppButton.vue'
import CheckBox from '../ui/CheckBox.vue'
import ComboInput from '../ui/ComboInput.vue'
import FileButton from '../ui/FileButton.vue'
import FormField from '../ui/FormField.vue'
import IconButton from '../ui/IconButton.vue'
import WritingArea from '../ui/WritingArea.vue'
import { placeOf } from './drafts'
import { code, inFence, lines, link, paragraph, wrap, type Edit } from './edit'
import { findEmoji, rememberEmoji, useEmoji, type Emoji } from './emoji'
import EmojiDialog from './EmojiDialog.vue'
import { personText, placeText, tokenAt } from './suggest'
import { useWritingStore } from './writing'

const props = defineProps<{ view: View; title: string }>()
const emit = defineEmits<{ sent: [] }>()
const { t } = useI18n()
const live = useLiveStore()
const writing = useWritingStore()
const emoji = useEmoji()
const { topicName, topicMeant } = useNames()
const area = useTemplateRef('area')

const place = computed(() => placeOf(props.view, live.me))
const draft = computed(() => writing.drafts[place.value])
const text = computed({ get: () => draft.value?.text ?? '', set: (text) => writing.write(place.value, { text }) })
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

// Suggestions.
const cursor = ref(-1)
const dismissed = ref<number>()
const token = computed(() => (cursor.value < 0 ? undefined : tokenAt(text.value, cursor.value)))
watch(() => token.value?.from, () => (dismissed.value = undefined))
watch(() => live.limits.emoji, (address) => void emoji.load(address), { immediate: true })
const channelNamed = (name: string) => [...live.channels.values()].find((c) => c.name === name) ?? [...live.channels.values()].find((c) => lower(c.name) === lower(name))
watch(() => (token.value?.kind === 'topic' ? channelNamed(token.value.channel)?.id : undefined), (id) => id && live.loadTopics(id).catch(() => {}))
interface Option { key: string; name: string; sign?: string; picture?: string; about?: string; put: string }
/** Names that begin with the text come first, then words in them, then the rest. */
function best<T>(list: T[], name: (one: T) => string, query: string) {
  const wanted = lower(query.trim())
  const rank = (one: T) => {
    const at = lower(name(one)).indexOf(wanted)
    return at < 0 ? 9 : at === 0 ? 0 : /\s/.test(lower(name(one))[at - 1]!) ? 1 : 2
  }
  return list.map((one) => ({ one, rank: rank(one) })).filter((r) => r.rank < 9).sort((a, b) => a.rank - b.rank).map((r) => r.one)
}
const counts = computed(() => {
  const all = new Map<string, number>()
  for (const name of live.people.values()) all.set(lower(name), (all.get(lower(name)) ?? 0) + 1)
  return all
})
const suggestions = computed((): Option[] => {
  const now = token.value
  if (!now || now.from === dismissed.value) return []
  if (now.kind === 'emoji') return findEmoji(emoji.all.value, now.query, 8).map((e) => ({ key: e.name, name: e.name.replaceAll('_', ' '), sign: e.character, picture: e.picture, put: `:${e.name}: ` }))
  if (now.kind === 'channel') {
    const list = [...live.channels.values()].filter((c) => !c.archived).sort((a, b) => Number(b.subscribed) - Number(a.subscribed) || byName(a, b))
    return best(list, (c) => c.name, now.query).slice(0, 8).map((c) => ({ key: String(c.id), name: c.name, sign: '#', put: `${placeText(c.id, c.name)} ` }))
  }
  if (now.kind === 'topic') {
    const at = channelNamed(now.channel)
    if (!at) return []
    const list = [...live.topics.get(at.id)?.values() ?? []].sort((a, b) => b.last - a.last)
    const name = (one: { name: string }) => one.name || t('messages.noTopic')
    return best(list, name, now.query).slice(0, 8).map((one) => ({ key: one.name, name: name(one), sign: '>', about: at.name, put: `${placeText(at.id, at.name, one.name)} ` }))
  }
  const silent = now.silent ? '_' : ''
  const everyone: Option[] = now.silent ? [] : [
    { key: '*all', name: 'all', about: t('compose.all'), put: '@**all** ' },
    ...(props.view.kind === 'channel' ? [{ key: '*topic', name: 'topic', about: t('compose.inTopic'), put: '@**topic** ' }] : []),
  ]
  const people = [...live.active].map((id) => ({ id, name: live.people.get(id) ?? '' })).filter((p) => p.name).sort((a, b) => collator.value.compare(a.name, b.name))
  const groups = live.groups.filter((g) => !g.deactivated && !/[*\n]/.test(g.name) && useful(g) && (now.silent || allows(live.groups, (g as unknown as { can_mention_group?: Value }).can_mention_group ?? g.id, live.me)))
  return best<Option>([
    ...people.map((p) => ({ key: String(p.id), name: p.name, sign: '@', put: `${personText(p.name, p.id, counts.value.get(lower(p.name)) === 1, now.silent)} ` })),
    ...everyone,
    ...groups.map((g) => ({ key: `g${g.id}`, name: groupName(g, t), sign: '@', about: t('compose.group'), put: `@${silent}*${g.name}* ` })),
  ], (o) => o.name, now.query).slice(0, 8)
})
function pick(option: Option) {
  const now = token.value!
  if (now.kind === 'emoji') rememberEmoji(option.key)
  const end = now.from + option.put.length
  // A space that is there already is enough.
  const to = text.value[cursor.value] === ' ' ? cursor.value + 1 : cursor.value
  area.value?.apply({ from: now.from, to, text: option.put, start: end, end })
}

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
const ready = computed(() => length.value > 0 && !tooLong.value && !waiting.value)
function send() {
  if (!ready.value) return
  if (needsTopic.value) return void (topicMissing.value = true)
  const to: View = props.view.kind === 'direct' ? { kind: 'direct', people: others(props.view.people, live.me) } : { kind: 'channel', channel: props.view.channel, topic: props.view.topic ?? topicMeant(topic.value) }
  for (const upload of uploads.value) upload.stop() // only those that failed are left
  writing.send(to, place.value, text.value)
  cursor.value = -1
  emit('sent')
  void nextTick(() => area.value?.focus())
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
defineExpose({ quote, add, can: computed(() => !reason.value) })
const guest = computed(() => live.role === roles.guest)
</script>

<template>
  <div v-if="reason" class="flex flex-wrap items-center gap-3 border-t border-hair px-4 py-3 sm:px-6">
    <p class="text-muted">{{ t(reason) }}</p>
    <AppButton v-if="reason === 'compose.notIn' && !guest" :disabled="joining" @click="join">{{ t('channels.join') }}</AppButton>
    <p v-if="joinFailed" role="alert" class="font-bold text-accent">{{ t('error.connection') }}</p>
  </div>
  <form v-else data-writing class="shrink-0 border-t border-hair px-4 pt-3 pb-2 sm:px-6" :aria-label="t('compose.to', { name: title })" @submit.prevent>
    <p v-if="writing.refusals[place]" role="alert" class="mb-2 font-bold text-accent">{{ t('compose.refused') }} <bdi>{{ writing.refusals[place] }}</bdi></p>
    <FormField v-if="asksTopic" :label="t('compose.topic')"  class="mb-2" :error="topicMissing ? t('compose.needsTopic') : undefined"><ComboInput v-model="topic" :options="topics" :most="60" @enter="$event.preventDefault(), area?.focus()" /></FormField>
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
    <div class="mt-1 flex flex-wrap items-center gap-x-1">
      <IconButton class="sm:hidden" icon="format" :label="t('compose.format')" :aria-expanded="formatting" @click="formatting = !formatting" />
      <div role="group" :aria-label="t('compose.format')" class="flex-wrap max-sm:order-last max-sm:w-full sm:flex" :class="formatting ? 'flex' : 'hidden'">
        <IconButton v-for="tool in tools" :key="tool.icon" :icon="tool.icon" :label="t(tool.label)" :aria-keyshortcuts="'keys' in tool ? tool.keys : undefined" :disabled="preview !== undefined" @mousedown.prevent @click="change(tool.edit)" />
      </div>
      <IconButton icon="smile" :label="t('compose.emoji')" :disabled="preview !== undefined" @click="openEmoji" />
      <FileButton :label="t('compose.files')" @files="add" />
      <IconButton icon="eye" :label="t('compose.preview')" :aria-pressed="preview !== undefined" :disabled="!length" @click="togglePreview" />
      <div class="ms-auto flex items-center gap-3">
        <div class="pointer-coarse:hidden max-sm:hidden"><CheckBox :model-value="writing.enterSends" :label="t('compose.enterSends')" @update:model-value="writing.setEnterSends" /></div>
        <AppButton variant="primary" :disabled="!ready" @click="send">{{ t('compose.send') }}</AppButton>
      </div>
    </div>
    <EmojiDialog v-model:open="choosing" @pick="pickEmoji" />
  </form>
</template>
