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
import PersonOnline from '../people/PersonOnline.vue'
import PersonStatus from '../people/PersonStatus.vue'
import AppButton from '../ui/AppButton.vue'

const emit = defineEmits<{ switch: []; write: [] }>()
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
// The order and the settings are apart from the counts, which change often.
const conversations = computed(() => [...live.conversations.values()].sort((a, b) => b.last - a.last).map((c) => ({ key: c.people.join(), view: { kind: 'direct', people: c.people } as View })))
const hidden = (its: View) => its.kind === 'direct' && its.people.length === 1 && live.muted.has(its.people[0]!)
const wanted = computed(() => conversations.value.filter((c) => !hidden(c.view) || here(c.view)))
const shownDirect = computed(() => (allDirect.value ? wanted.value : wanted.value.filter((c, i) => i < few || unreadAt(c.view) || here(c.view))))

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
  if (channel === undefined) return []
  return [...live.topics.get(channel)?.values() ?? []].sort((a, b) => b.last - a.last)
    .map(({ name }) => ({ name, view: { kind: 'channel', channel, topic: name } as View, muted: live.policyOf(channel, name) === policies.muted }))
})
const shown = computed(() => (allTopics.value ? topics.value : shownTopics(topics.value, (topic) => unreadAt(topic.view), view.value?.kind === 'channel' ? view.value.topic : undefined)))

const entry = 'flex min-h-11 items-center gap-2 border-s-4 ps-3 pe-4 focus-visible:-outline-offset-3'
const look = (open: boolean) => [entry, open ? 'border-selected-rule bg-selected font-bold text-selected-ink' : 'border-transparent hover:bg-tag']
</script>

<template>
  <div class="grid gap-2 px-4 pb-3"><AppButton variant="primary" @click="emit('write')">{{ t('compose.new') }}</AppButton><AppButton class="w-full" aria-keyshortcuts="Control+K Meta+K" @click="emit('switch')">{{ t('switch.title') }}</AppButton></div>
  <RouterLink to="/" :aria-current="route.path === '/' ? 'page' : undefined" :class="look(route.path === '/')" class="font-bold">{{ t('nav.inbox') }}<UnreadCount :count="total" :more="live.unreadMissing" /></RouterLink>
  <RouterLink v-if="live.scheduled.length || live.reminders.length || route.path === '/scheduled'" to="/scheduled" :aria-current="route.path === '/scheduled' ? 'page' : undefined" :class="look(route.path === '/scheduled')">{{ t('schedule.title') }}</RouterLink>
  <template v-if="wanted.length">
    <h2 class="mt-4 px-4 text-sm text-muted">{{ t('nav.direct') }}</h2>
    <ul class="py-1">
      <li v-for="c in shownDirect" :key="c.key">
        <RouterLink :to="address(c.view)" :aria-current="here(c.view) ? 'page' : undefined" :class="look(here(c.view))"><bdi class="min-w-0 wrap-anywhere">{{ c.view.kind === 'direct' ? peopleName(c.view.people) : '' }}</bdi><PersonOnline v-if="c.view.kind === 'direct' && c.view.people.length === 1" :id="c.view.people[0]!" /><PersonStatus v-if="c.view.kind === 'direct' && c.view.people.length === 1" :id="c.view.people[0]!" class="shrink-0" /><UnreadCount :count="unreadAt(c.view)" /></RouterLink>
      </li>
    </ul>
    <AppButton v-if="allDirect || shownDirect.length < wanted.length" variant="tab" class="w-full text-sm" @click="allDirect = !allDirect">{{ allDirect ? t('nav.fewer') : t('nav.all') }}</AppButton>
  </template>
  <h2 class="mt-4 px-4 text-sm text-muted"><RouterLink to="/channels" class="inline-flex min-h-11 items-center underline">{{ t('nav.channels') }}</RouterLink></h2>
  <ul v-if="channels.length" class="py-1">
    <li v-for="c in channels" :key="c.id">
      <RouterLink :to="address({ kind: 'channel', channel: c.id })" :aria-current="here({ kind: 'channel', channel: c.id }) ? 'page' : undefined" :class="[look(here({ kind: 'channel', channel: c.id })), { 'font-bold': c.id === openChannel, 'text-muted': c.muted && c.id !== openChannel }]"><bdi class="min-w-0 wrap-anywhere">{{ c.name }}</bdi><UnreadCount :count="countOf.get(c.id) ?? 0" /></RouterLink>
      <ul v-if="c.id === openChannel && topics.length" :aria-label="t('nav.topics', { channel: c.name })">
        <li v-for="topic in shown" :key="topic.name">
          <RouterLink :to="address(topic.view)" :aria-current="here(topic.view) ? 'page' : undefined" :class="[look(here(topic.view)), { 'text-muted': topic.muted && !here(topic.view) }]" class="min-h-9 text-sm"><bdi class="min-w-0 ps-3 wrap-anywhere">{{ topicName(topic.name) }}</bdi><UnreadCount :count="unreadAt(topic.view)" /></RouterLink>
        </li>
        <li v-if="allTopics || shown.length < topics.length"><AppButton variant="tab" class="w-full text-sm" @click="allTopics = !allTopics">{{ allTopics ? t('nav.fewer') : t('nav.all') }}</AppButton></li>
      </ul>
    </li>
  </ul>
  <p v-else-if="live.ready" class="px-4 py-2 text-muted">{{ t('channels.empty') }}</p>
  <RouterLink v-if="session.administrator" to="/administration" :class="entry" class="mt-4 border-transparent font-bold hover:bg-tag">{{ t('admin.title') }}</RouterLink>
</template>
