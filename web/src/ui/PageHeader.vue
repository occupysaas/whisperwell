<script setup lang="ts">
// The page's title, with its actions at the other end. `plain` keeps a title
// that people wrote as they wrote it, not in capitals.
defineProps<{ title: string; plain?: boolean }>()
</script>

<template>
  <div class="mb-6 flex flex-wrap items-center gap-4">
    <h1 tabindex="-1" :dir="plain ? 'auto' : undefined" :class="{ 'tracking-normal normal-case': plain }" class="min-w-0 grow text-2xl sm:text-3xl">{{ title }}</h1>
    <slot />
  </div>
</template>
