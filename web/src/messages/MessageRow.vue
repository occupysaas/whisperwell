<script setup lang="ts">
import { computed } from 'vue'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { addressOf, viewOf } from './addresses'
import MessageContent from './MessageContent.vue'
import type { Row } from './rows'

const props = defineProps<{ row: Row; chosen: boolean }>()
const live = useLiveStore()
const { formatClock, formatTime } = useDates()
const m = computed(() => props.row.message)
const name = computed(() => live.people.get(m.value.sender_id) || m.value.sender_full_name)
const letter = computed(() => [...name.value.trim()][0]?.toLocaleUpperCase())
const when = computed(() => new Date(m.value.timestamp * 1000).toISOString())
const address = computed(() => addressOf(viewOf(m.value, live.me), { near: m.value.id, name: live.channels.get(m.value.stream_id ?? 0)?.name }))
</script>

<template>
  <article :data-message="m.id" :aria-labelledby="`sender-${m.id} time-${m.id}`" class="grid grid-cols-[2.5rem_minmax(0,1fr)_auto] gap-x-3 px-4 sm:px-6" :class="[row.sender ? 'pt-3' : 'pt-1', { 'bg-selected': chosen }]">
    <span v-if="row.sender" aria-hidden="true" class="row-span-2 grid size-10 place-items-center rounded bg-tag font-bold">{{ letter }}</span>
    <p :id="`sender-${m.id}`" class="col-start-2 min-w-0 font-bold wrap-anywhere" :class="{ 'sr-only': !row.sender }"><bdi>{{ name }}</bdi></p>
    <MessageContent :me="live.me" :html="m.content" class="col-start-2" />
    <RouterLink :id="`time-${m.id}`" :to="address" class="col-start-3 row-start-1 text-sm text-muted hover:underline"><time :datetime="when" :title="formatTime(when)">{{ formatClock(when) }}</time></RouterLink>
  </article>
</template>
