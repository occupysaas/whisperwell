<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import { useNames } from '../navigation/names'
import type { View } from './addresses'

// Who is writing here now. It always has its place, so that nothing moves, and screen
// readers don't read it out by themselves, as it changes all the time.
const props = defineProps<{ view: View }>()
const { t } = useI18n()
const live = useLiveStore()
const { peopleName } = useNames()
const who = computed(() => live.typing(props.view))
</script>

<template>
  <p class="h-5 shrink-0 truncate px-4 text-sm text-muted sm:px-6" data-typing>{{ !who.length ? '' : who.length > 3 ? t('typing.many') : t('typing.now', { names: peopleName(who) }) }}</p>
</template>
