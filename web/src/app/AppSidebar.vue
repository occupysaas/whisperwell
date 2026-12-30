<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { policies, useLiveStore } from '../live/live'
import { keyOf } from '../live/unread'
import { others, viewAt, type View } from '../messages/addresses'
import { byName, useInbox } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import { shownTopics } from '../navigation/topics'
import UnreadCount from '../navigation/UnreadCount.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'

const emit = defineEmits<{ switch: [] }>()
const { t } = useI18n()
const session = useSessionStore()
const live = useLiveStore()
const route = useRoute()
const { total, countOf } = useInbox()
const { topicName, peopleName, address } = useNames()

const view = computed(() => (route.meta.fills ? viewAt(route.params, route.query)?.view : undefined))
const here = (its: View) => view.value !== undefined && its.kind === view.value.kind && (its.kind === 'direct'
  ? view.value.kind === 'direct' && its.people.join() === others(view.value.people, live.me).join()
  : view.value.kind === 'channel' && its.channel === view.value.channel && its.topic?.toLowerCase() === view.value.topic?.toLowerCase())
const unreadAt = (its: View) => live.unread.places.get(keyOf(its))?.ids.size ?? 0

const few = 8
const allDirect = ref(false)
const directs = computed(() => {
  const all = [...live.conversations.values()].sort((a, b) => b.last - a.last).map((c) => {
    const its: View = { kind: 'direct', people: c.people }
    return { key: c.people.join(), view: its, name: peopleName(c.people), unread: unreadAt(its) }
  })
  return { all, shown: allDirect.value ? all : all.filter((c, i) => i < few || c.unread || here(c.view)) }
})

const channels = computed(() => [...live.channels.values()].filter((c) => c.subscribed).sort(byName))
const openChannel = computed(() => (view.value?.kind === 'channel' ? view.value.channel : undefined))
const allTopics = ref(false)
watch(openChannel, () => (allTopics.value = false))
// Also after the state began again. Without all topics, the known ones are shown.
watch([openChannel, () => live.ready && live.complete], () => {
  if (openChannel.value !== undefined && live.ready) live.loadTopics(openChannel.value).catch(() => {})
}, { immediate: true })
const topics = computed(() => {
  const channel = openChannel.value
  if (channel === undefined) return { all: [], shown: [] }
  const all = [...live.topics.get(channel)?.values() ?? []].map((topic) => {
    const its: View = { kind: 'channel', channel, topic: topic.name }
    return { ...topic, view: its, unread: unreadAt(its), muted: live.policyOf(channel, topic.name) === policies.muted }
  })
  const shown = shownTopics(all, view.value?.kind === 'channel' ? view.value.topic : undefined).map((one) => one.name)
  return { all, shown: (allTopics.value ? [...all].sort((a, b) => b.last - a.last) : all.filter((one) => shown.includes(one.name)).sort((a, b) => b.last - a.last)) }
})

const entry = 'flex min-h-11 items-center gap-2 border-s-4 ps-3 pe-4 focus-visible:-outline-offset-3'
const look = (open: boolean) => [entry, open ? 'border-selected-rule bg-selected font-bold text-selected-ink' : 'border-transparent hover:bg-tag']
</script>

<template>
  <div class="px-4 pb-3"><AppButton class="w-full" aria-keyshortcuts="Control+K Meta+K" @click="emit('switch')">{{ t('switch.title') }}</AppButton></div>
  <RouterLink to="/" :aria-current="route.path === '/' ? 'page' : undefined" :class="look(route.path === '/')" class="font-bold">{{ t('nav.inbox') }}<UnreadCount :count="total" :more="live.unreadMissing" /></RouterLink>
  <template v-if="directs.all.length">
    <h2 class="mt-4 px-4 text-sm text-muted">{{ t('nav.direct') }}</h2>
    <ul class="py-1">
      <li v-for="c in directs.shown" :key="c.key">
        <RouterLink :to="address(c.view)" :aria-current="here(c.view) ? 'page' : undefined" :class="look(here(c.view))"><bdi class="min-w-0 wrap-anywhere">{{ c.name }}</bdi><UnreadCount :count="c.unread" /></RouterLink>
      </li>
    </ul>
    <AppButton v-if="allDirect || directs.shown.length < directs.all.length" variant="tab" class="w-full text-sm" @click="allDirect = !allDirect">{{ allDirect ? t('nav.fewer') : t('nav.all') }}</AppButton>
  </template>
  <h2 class="mt-4 px-4 text-sm text-muted">{{ t('nav.channels') }}</h2>
  <ul v-if="channels.length" class="py-1">
    <li v-for="c in channels" :key="c.id">
      <RouterLink :to="address({ kind: 'channel', channel: c.id })" :aria-current="here({ kind: 'channel', channel: c.id }) ? 'page' : undefined" :class="[look(here({ kind: 'channel', channel: c.id })), { 'font-bold': c.id === openChannel, 'text-muted': c.muted && c.id !== openChannel }]"><bdi class="min-w-0 wrap-anywhere">{{ c.name }}</bdi><UnreadCount :count="countOf.get(c.id) ?? 0" /></RouterLink>
      <ul v-if="c.id === openChannel && topics.all.length" :aria-label="t('nav.topics', { channel: c.name })">
        <li v-for="topic in topics.shown" :key="topic.name">
          <RouterLink :to="address(topic.view)" :aria-current="here(topic.view) ? 'page' : undefined" :class="[look(here(topic.view)), { 'text-muted': topic.muted && !here(topic.view) }]" class="min-h-9 text-sm"><bdi class="min-w-0 ps-3 wrap-anywhere">{{ topicName(topic.name) }}</bdi><UnreadCount :count="topic.unread" /></RouterLink>
        </li>
        <li v-if="allTopics || topics.shown.length < topics.all.length"><AppButton variant="tab" class="w-full text-sm" @click="allTopics = !allTopics">{{ allTopics ? t('nav.fewer') : t('nav.all') }}</AppButton></li>
      </ul>
    </li>
  </ul>
  <p v-else-if="live.ready" class="px-4 py-2 text-muted">{{ t('channels.empty') }}</p>
  <RouterLink v-if="session.administrator" to="/administration" :class="entry" class="mt-4 border-transparent font-bold hover:bg-tag">{{ t('admin.title') }}</RouterLink>
</template>
