<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'

// Stands beside the name of a bot, because nobody is behind it.
defineProps<{ id: number }>()
const { t } = useI18n()
const live = useLiveStore()
</script>

<template>
  <span v-if="live.bots.has(id)" class="inline-block rounded bg-tag px-1.5 align-middle text-sm font-normal">{{ t('bots.mark') }}</span>
</template>
