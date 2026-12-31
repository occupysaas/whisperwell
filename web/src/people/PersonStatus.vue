<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import { shown } from '../writing/emoji'

// What someone says that they are doing. Beside a name only the emoji is shown, and the text
// for whoever points at it. `full` shows the text too.
const props = defineProps<{ id: number; full?: boolean }>()
const { t } = useI18n()
const live = useLiveStore()
const status = computed(() => live.statuses.get(props.id))
const look = computed(() => status.value?.emoji && shown(status.value.emoji, live.ownEmoji))
const emoji = computed(() => status.value?.emoji?.emoji_name.replaceAll('_', ' '))
const text = computed(() => [emoji.value, status.value?.text].filter(Boolean).join(', '))
</script>

<template>
  <span v-if="status && (look || full)" class="inline-flex min-w-0 max-w-full items-center gap-1 align-middle font-normal" :title="text">
    <img v-if="look && look.picture" :src="look.picture" alt="" class="size-5 shrink-0 object-contain">
    <span v-else-if="look && look.character" aria-hidden="true">{{ look.character }}</span>
    <bdi v-if="full && status.text" aria-hidden="true" class="truncate text-sm text-muted">{{ status.text }}</bdi>
    <span class="sr-only">{{ t('status.of', { text }) }}</span>
  </span>
</template>
