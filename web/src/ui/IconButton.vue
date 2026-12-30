<script setup lang="ts">
import { useTemplateRef } from 'vue'
import AppIcon, { type IconName } from './AppIcon.vue'

// `text` is shown beside the icon where there is room.
defineProps<{ icon: IconName; label: string; text?: string }>()
const button = useTemplateRef('button')
defineExpose({ focus: () => button.value?.focus() })
const classes = 'inline-flex h-11 min-w-11 shrink-0 cursor-pointer items-center justify-center rounded border border-transparent enabled:hover:border-current disabled:cursor-not-allowed disabled:opacity-40 aria-pressed:border-selected-rule aria-pressed:bg-selected aria-pressed:text-selected-ink'
</script>

<template>
  <button ref="button" type="button" :aria-label="text ? `${label}: ${text}` : label" :title="label" :class="classes"><AppIcon :name="icon" /><span v-if="text" class="ms-2 me-2 max-w-48 truncate font-bold max-sm:hidden"><bdi>{{ text }}</bdi></span></button>
</template>
