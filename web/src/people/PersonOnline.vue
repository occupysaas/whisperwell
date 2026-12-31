<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'

// A dot beside the name of someone who is here now.
defineProps<{ id: number }>()
const { t } = useI18n()
const live = useLiveStore()
</script>

<template>
  <span v-if="live.online.has(id)" class="inline-block shrink-0 align-middle" :title="t('presence.online')"><span aria-hidden="true" class="block size-2.5 rounded-full bg-selected-rule" /><span class="sr-only">{{ t('presence.online') }}</span></span>
</template>
