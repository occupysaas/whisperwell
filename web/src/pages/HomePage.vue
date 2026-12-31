<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { useLiveStore } from '../live/live'
import type { Unread } from '../live/unread'
import type { View } from '../messages/addresses'
import { useInbox } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import UnreadCount from '../navigation/UnreadCount.vue'
import NotificationOffer from '../notifications/NotificationOffer.vue'
import EmptyState from '../ui/EmptyState.vue'
import IconButton from '../ui/IconButton.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'

// The inbox: everything unread that isn't muted.
const { t } = useI18n()
const live = useLiveStore()
const { direct, channels } = useInbox()
const { topicName, peopleName, address } = useNames()
const failed = ref(false)

// Without a name, the server would take the whole channel.
const unnamed = 'general chat'
// The event that follows takes it out of the list.
async function markRead({ view, ids }: Unread) {
  failed.value = false
  try {
    if (view.kind === 'channel') await zulip('post', '/mark_topic_as_read', { values: { stream_id: view.channel, topic_name: view.topic || unnamed } })
    else await zulip('post', '/messages/flags', { values: { messages: [...ids], op: 'add', flag: 'read' } })
  } catch {
    failed.value = true
  }
}
const nameOf = (view: View) => (view.kind === 'direct' ? peopleName(view.people) : `${live.channels.get(view.channel)?.name}, ${topicName(view.topic!)}`)
const row = 'flex items-center gap-2 border-b border-hair'
const link = 'flex min-h-11 min-w-0 grow items-center gap-2 px-2 hover:bg-tag focus-visible:-outline-offset-3'
</script>

<template>
  <div class="mx-auto max-w-3xl">
    <h1 tabindex="-1" class="mb-4 text-2xl">{{ t('nav.inbox') }}</h1>
    <p v-if="failed" role="alert" class="mb-4 font-bold text-accent">{{ t('error.connection') }}</p>
    <NotificationOffer />
    <LoadingSpinner v-if="!live.ready" />
    <EmptyState v-else-if="!direct.length && !channels.length" quiet :title="t('inbox.empty')" :text="t('home.text')" />
    <section v-if="direct.length" class="mb-6">
      <h2 class="px-2 text-base">{{ t('nav.direct') }}</h2>
      <ul>
        <li v-for="u in direct" :key="u.key" :class="row">
          <RouterLink :to="address(u.view)" :class="link"><bdi class="min-w-0 wrap-anywhere">{{ nameOf(u.view) }}</bdi><UnreadCount :count="u.ids.size" /></RouterLink>
          <IconButton icon="check" :label="`${t('inbox.read')}: ${nameOf(u.view)}`" @click="markRead(u)" />
        </li>
      </ul>
    </section>
    <section v-for="c in channels" :key="c.channel.id" class="mb-6">
      <h2 class="text-base normal-case tracking-normal"><RouterLink :to="address({ kind: 'channel', channel: c.channel.id })" class="inline-flex min-h-11 items-center px-2 hover:underline"><bdi class="wrap-anywhere">{{ c.channel.name }}</bdi></RouterLink></h2>
      <ul>
        <li v-for="u in c.topics" :key="u.key" :class="row">
          <RouterLink :to="address(u.view)" :class="link"><bdi class="min-w-0 wrap-anywhere">{{ topicName(u.view.kind === 'channel' ? u.view.topic! : '') }}</bdi><UnreadCount :count="u.ids.size" /></RouterLink>
          <IconButton icon="check" :label="`${t('inbox.read')}: ${nameOf(u.view)}`" @click="markRead(u)" />
        </li>
      </ul>
    </section>
  </div>
</template>
