<script setup lang="ts">
// Wrong on purpose: scripts/check-canary.mjs expects one error in the script
// and one in the template. If either goes unreported, type checking is broken.
const inScript: number = 'not a number'
const props = defineProps<{ title: string }>()
</script>

<template>
  <p :title="props.title">{{ props.missingInTemplate }} {{ inScript }}</p>
</template>
