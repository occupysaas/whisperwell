<script setup lang="ts">
// A small button that is on or off, such as a reaction with how many chose it.
defineProps<{ label: string; on: boolean }>()
</script>

<template>
  <button type="button" :aria-label="label" :title="label" :aria-pressed="on" class="inline-flex min-h-8 max-w-full cursor-pointer items-center gap-1.5 rounded-full border border-hair bg-tag px-2.5 text-sm hover:border-current aria-pressed:border-selected-rule aria-pressed:bg-selected aria-pressed:font-bold aria-pressed:text-selected-ink pointer-coarse:min-h-11"><slot /></button>
</template>
