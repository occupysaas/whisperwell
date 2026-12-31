<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useLiveStore } from '../live/live'

// Someone's picture, or the first letter of their name. The name stands beside it, so
// screen readers don't hear it twice.
const props = defineProps<{ id: number; name: string }>()
const live = useLiveStore()
const address = computed(() => live.pictures.get(props.id))
const failed = ref(false)
watch(address, () => { failed.value = false })
const letter = computed(() => [...props.name.trim()][0]?.toLocaleUpperCase())
</script>

<template>
  <img v-if="address && !failed" :src="address" alt="" loading="lazy" class="rounded object-cover" @error="failed = true">
  <span v-else aria-hidden="true" class="grid place-items-center rounded bg-tag font-bold">{{ letter }}</span>
</template>
