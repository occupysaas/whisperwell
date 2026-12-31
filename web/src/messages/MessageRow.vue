<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { addressOf, viewOf } from './addresses'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import IconButton from '../ui/IconButton.vue'
import ReactionList from './ReactionList.vue'
import type { Reaction } from './message'
import MessageContent from './MessageContent.vue'
import type { Row } from './rows'

const props = defineProps<{ row: Row; chosen: boolean; quotable?: boolean }>()
const emit = defineEmits<{ quote: []; copy: []; pick: []; react: [reaction: Reaction] }>()
const { t } = useI18n()
const live = useLiveStore()
const actions = computed(() => [{ value: 'react' as const, label: t('message.react') }, ...(props.quotable ? [{ value: 'quote' as const, label: t('message.quote') }] : []), { value: 'copy' as const, label: t('message.copyLink') }])
const use = (action: 'react' | 'quote' | 'copy') => (action === 'react' ? emit('pick') : action === 'quote' ? emit('quote') : emit('copy'))
const { formatClock, formatTime } = useDates()
const m = computed(() => props.row.message)
const name = computed(() => live.people.get(m.value.sender_id) || m.value.sender_full_name)
const letter = computed(() => [...name.value.trim()][0]?.toLocaleUpperCase())
const when = computed(() => new Date(m.value.timestamp * 1000).toISOString())
const address = computed(() => addressOf(viewOf(m.value, live.me), { near: m.value.id, name: live.channels.get(m.value.stream_id ?? 0)?.name }))
</script>

<template>
  <article :data-message="m.id" :aria-labelledby="`sender-${m.id} time-${m.id}`" class="group relative grid grid-cols-[2.5rem_minmax(0,1fr)_auto] gap-x-3 px-4 sm:px-6" :class="[row.sender ? 'pt-3' : 'pt-1', { 'bg-selected': chosen }]">
    <span v-if="row.sender" aria-hidden="true" class="row-span-2 grid size-10 place-items-center rounded bg-tag font-bold">{{ letter }}</span>
    <p :id="`sender-${m.id}`" class="col-start-2 min-w-0 font-bold wrap-anywhere" :class="{ 'sr-only': !row.sender }"><bdi>{{ name }}</bdi></p>
    <MessageContent :me="live.me" :html="m.content" class="col-start-2" />
    <ReactionList v-if="m.reactions?.length" :reactions="m.reactions" class="col-start-2 mt-2" @react="emit('react', $event)" />
    <div class="relative col-start-3 row-span-3 row-start-1 text-end">
      <RouterLink :id="`time-${m.id}`" :to="address" class="text-sm text-muted hover:underline"><time :datetime="when" :title="formatTime(when)">{{ formatClock(when) }}</time></RouterLink>
      <div class="absolute end-full -top-2 z-2 me-2 flex rounded border border-hair bg-bg opacity-0 group-hover:opacity-100 focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100 pointer-coarse:static pointer-coarse:-my-2 pointer-coarse:me-0 pointer-coarse:grid pointer-coarse:justify-items-end pointer-coarse:border-transparent pointer-coarse:bg-transparent pointer-coarse:opacity-100">
        <IconButton icon="smile" :label="t('message.react')" class="pointer-coarse:hidden" @click="emit('pick')" />
        <ChoiceMenu icon="more" :label="t('message.menu')" :options="actions" @choose="use" />
      </div>
    </div>
  </article>
</template>
