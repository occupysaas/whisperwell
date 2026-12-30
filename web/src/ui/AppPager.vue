<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import IconButton from './IconButton.vue'

// Under a list that has more than one page. `start` counts from 0.
const props = defineProps<{ total: number; size: number }>()
const start = defineModel<number>('start', { required: true })
const { t, locale } = useI18n()
const number = computed(() => new Intl.NumberFormat(locale.value))
const last = computed(() => Math.min(start.value + props.size, props.total))
</script>

<template>
  <div v-if="total > size || start > 0" class="flex items-center gap-2 border-t border-hair pt-3">
    <IconButton icon="back" :label="t('pager.previous')" :disabled="start === 0" @click="start = Math.max(0, start - size)" />
    <p role="status">{{ t('pager.shown', { from: number.format(Math.min(start + 1, last)), to: number.format(last), total: number.format(total) }) }}</p>
    <IconButton icon="arrow" :label="t('pager.next')" :disabled="last >= total" @click="start += size" />
  </div>
</template>
