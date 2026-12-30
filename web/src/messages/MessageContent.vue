<script setup lang="ts">
// The only component that puts HTML into a page. It comes from our server, which has
// made it safe (M3).
defineProps<{ html: string }>()
</script>

<template>
  <div class="content wrap-anywhere" dir="auto" v-html="html" />
</template>

<style scoped>
.content :deep(p + p) {
  margin-block-start: 0.5rem;
}
.content :deep(a) {
  color: var(--accent);
  text-decoration: underline;
}
.content :deep(pre) {
  overflow-x: auto;
}
.content :deep(img) {
  max-width: 100%;
}
</style>
