<script setup lang="ts">
// One option of a poll. It fills up with its share of the voters, in percent. A few
// names stand below it, and more show when someone points at it.
defineProps<{ text: string; count: number; names: string; few: boolean; share: number; on: boolean; disabled?: boolean }>()
</script>

<template>
  <button type="button" :disabled="disabled" :aria-pressed="on" :title="few ? undefined : names" class="relative block min-h-11 w-full overflow-hidden rounded border border-hair px-3 py-2 text-start enabled:cursor-pointer enabled:hover:border-current aria-pressed:border-selected-rule">
    <span aria-hidden="true" class="absolute inset-y-0 start-0" :class="on ? 'bg-selected' : 'bg-tag'" :style="{ width: `${share}%` }" />
    <span class="relative flex items-start gap-3">
      <span class="min-w-0 grow wrap-anywhere">
        <bdi :class="{ 'font-bold': on }">{{ text }}</bdi>
        <bdi v-if="names && few" class="block text-sm">{{ names }}</bdi>
      </span>
      <span class="font-bold">{{ count }}</span>
    </span>
  </button>
</template>
