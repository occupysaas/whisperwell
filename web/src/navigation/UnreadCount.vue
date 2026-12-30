<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

/** `more` is for a number that is only the least it can be. */
const props = defineProps<{ count: number; more?: boolean }>()
const { t, n } = useI18n()
const shown = computed(() => n(Math.min(props.count, 999)) + (props.more || props.count > 999 ? '+' : ''))
</script>

<template>
  <span v-if="count" class="ms-auto shrink-0 rounded bg-tag px-2 text-sm font-bold text-ink"><span class="sr-only">{{ t('unread.count', { n: shown }) }}</span><span aria-hidden="true">{{ shown }}</span></span>
</template>
