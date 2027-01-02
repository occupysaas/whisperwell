<script setup lang="ts">
import { computed, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { addressOf, viewOf } from './addresses'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import IconButton from '../ui/IconButton.vue'
import ReactionList from './ReactionList.vue'
import type { Reaction } from './message'
import { pollOf } from './poll'
import PartsCard from './PartsCard.vue'
import PollCard from './PollCard.vue'
import HiddenMessage from './HiddenMessage.vue'
import MessageContent from './MessageContent.vue'
import type { Row } from './rows'
import { shownPerson } from '../people/profile'
import NameButton from '../ui/NameButton.vue'
import BotMark from '../bots/BotMark.vue'
import PersonPicture from '../people/PersonPicture.vue'
import PersonStatus from '../people/PersonStatus.vue'
import EditBox from '../writing/EditBox.vue'
import { useWritingStore } from '../writing/writing'

const props = defineProps<{ row: Row; chosen: boolean; quotable?: boolean; editable?: boolean; movable?: boolean; deletable?: boolean }>()
const emit = defineEmits<{ quote: []; copy: []; pick: []; edit: []; move: []; remind: []; remove: []; react: [reaction: Reaction]; changed: [] }>()
const { t } = useI18n()
const live = useLiveStore()
const writing = useWritingStore()
const actions = computed(() => [{ value: 'react' as const, label: t('message.react') }, ...(props.quotable && !hidden.value ? [{ value: 'quote' as const, label: t('message.quote') }] : []), { value: 'copy' as const, label: t('message.copyLink') }, { value: 'remind' as const, label: t('reminder.action') },
  ...(props.editable ? [{ value: 'edit' as const, label: t('message.edit') }] : []),
  ...(props.movable ? [{ value: 'move' as const, label: t('move.action') }] : []), ...(props.deletable ? [{ value: 'remove' as const, label: t('action.delete') }] : [])])
function use(action: 'react' | 'quote' | 'copy' | 'edit' | 'move' | 'remind' | 'remove') {
  if (action === 'react') emit('pick')
  else if (action === 'quote') emit('quote')
  else if (action === 'copy') emit('copy')
  else if (action === 'edit') emit('edit')
  else if (action === 'move') emit('move')
  else if (action === 'remind') emit('remind')
  else emit('remove')
}
const { formatClock, formatTime } = useDates()
const m = computed(() => props.row.message)
const poll = computed(() => pollOf(m.value))
const name = computed(() => live.people.get(m.value.sender_id) || m.value.sender_full_name)
// The server's own bots have no profile.
const profiled = computed(() => live.people.has(m.value.sender_id) && !live.serverBots.has(m.value.sender_id))
const hidden = computed(() => live.isHidden(m.value))
async function show() {
  live.revealed.add(m.value.id)
  await nextTick()
  document.querySelector<HTMLElement>(`[data-message="${m.value.id}"]`)?.focus() // the button is gone
}
const when = computed(() => new Date(m.value.timestamp * 1000).toISOString())
const edited = computed(() => {
  const time = m.value.last_edit_timestamp ?? m.value.last_moved_timestamp
  return time ? new Date(time * 1000).toISOString() : undefined
})
const address = computed(() => addressOf(viewOf(m.value, live.me), { near: m.value.id, name: live.channels.get(m.value.stream_id ?? 0)?.name }))
</script>

<template>
  <article :data-message="m.id" tabindex="-1" :aria-labelledby="`sender-${m.id} time-${m.id}`" :aria-describedby="`text-${m.id}`" class="group focus-visible:-outline-offset-3 relative grid grid-cols-[2.5rem_minmax(0,1fr)_auto] gap-x-3 px-4 sm:px-6" :class="[row.sender ? 'pt-3' : 'pt-1', { 'bg-selected': chosen }]">
    <PersonPicture v-if="row.sender" :id="m.sender_id" :name="name" :class="{ 'cursor-pointer': profiled }" class="row-span-2 size-10" @click="profiled && (shownPerson = m.sender_id)" />
    <p class="col-start-2 min-w-0 font-bold wrap-anywhere" :class="{ 'sr-only': !row.sender }"><NameButton v-if="row.sender && profiled" @click="shownPerson = m.sender_id"><bdi :id="`sender-${m.id}`">{{ name }}</bdi></NameButton><bdi v-else :id="`sender-${m.id}`">{{ name }}</bdi><BotMark :id="m.sender_id" class="ms-1.5" /><PersonStatus v-if="row.sender && !hidden" :id="m.sender_id" class="ms-1.5" /></p>
    <EditBox v-if="writing.edits[m.id]" :message="m" class="col-start-2" />
    <HiddenMessage v-else-if="hidden" :id="`text-${m.id}`" class="col-start-2" @show="show" />
    <PollCard v-else-if="poll" :id="`text-${m.id}`" :message="m" :poll="poll" :open="!live.channels.get(m.stream_id ?? 0)?.archived" class="col-start-2" @changed="emit('changed')" />
    <PartsCard v-else-if="m.whisperwell_parts?.length" :id="`text-${m.id}`" :key="m.id" :message="m.id" :parts="m.whisperwell_parts" :me="live.me" :words="m.flags.includes('has_alert_word') ? live.alertWords : undefined" :open="!live.channels.get(m.stream_id ?? 0)?.archived" class="col-start-2" />
    <MessageContent v-else :id="`text-${m.id}`" :me="live.me" :html="m.content" :words="m.flags.includes('has_alert_word') ? live.alertWords : undefined" class="col-start-2" />
    <p v-if="edited && !hidden && !writing.edits[m.id]" class="col-start-2 text-sm text-muted"><time :datetime="edited" :title="formatTime(edited)">{{ t(m.last_edit_timestamp ? 'message.edited' : 'message.moved') }}</time></p>
    <ReactionList v-if="m.reactions?.length && !hidden" :reactions="m.reactions" class="col-start-2 mt-2" @react="emit('react', $event)" />
    <div class="relative col-start-3 row-span-4 row-start-1 text-end">
      <RouterLink :id="`time-${m.id}`" :to="address" class="text-sm text-muted hover:underline"><time :datetime="when" :title="formatTime(when)">{{ formatClock(when) }}</time></RouterLink>
      <div v-if="!writing.edits[m.id]" class="absolute end-full -top-2 z-2 me-2 flex rounded border border-hair bg-bg opacity-0 group-hover:opacity-100 focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100 pointer-coarse:static pointer-coarse:-my-2 pointer-coarse:me-0 pointer-coarse:grid pointer-coarse:justify-items-end pointer-coarse:border-transparent pointer-coarse:bg-transparent pointer-coarse:opacity-100">
        <IconButton icon="smile" :label="t('message.react')" class="pointer-coarse:hidden" @click="emit('pick')" />
        <ChoiceMenu icon="more" :label="t('message.menu')" :options="actions" @choose="use" />
      </div>
    </div>
  </article>
</template>
