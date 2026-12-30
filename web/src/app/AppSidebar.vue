<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { collator } from '../i18n'
import { useLiveStore } from '../live/live'
import { addressOf } from '../messages/addresses'
import { useSessionStore } from '../stores/session'

// Only names until W3, which adds counts, topics and direct messages.
const { t } = useI18n()
const session = useSessionStore()
const live = useLiveStore()
const route = useRoute()
const channels = computed(() => [...live.channels.values()].filter((c) => c.subscribed).sort((a, b) => collator.value.compare(a.name, b.name)))
const open = computed(() => (route.name === 'channel' ? parseInt(String(route.params.channel)) : undefined))
const entry = 'flex min-h-11 items-center border-s-4 ps-3 pe-4 focus-visible:-outline-offset-3'
</script>

<template>
  <h2 class="px-4 text-sm text-muted">{{ t('nav.channels') }}</h2>
  <ul v-if="channels.length" class="py-2">
    <li v-for="c in channels" :key="c.id">
      <RouterLink :to="addressOf({ kind: 'channel', channel: c.id }, { name: c.name })" :aria-current="c.id === open ? 'page' : undefined" :class="[entry, c.id === open ? 'border-selected-rule bg-selected font-bold text-selected-ink' : 'border-transparent hover:bg-tag']"><bdi class="min-w-0 wrap-anywhere">{{ c.name }}</bdi></RouterLink>
    </li>
  </ul>
  <p v-else-if="live.ready" class="px-4 py-2 text-muted">{{ t('channels.empty') }}</p>
  <RouterLink v-if="session.administrator" to="/administration" :class="entry" class="mt-4 border-transparent font-bold hover:bg-tag">{{ t('admin.title') }}</RouterLink>
</template>
