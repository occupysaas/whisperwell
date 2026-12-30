<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'

// Says why an area is empty or failed, with an optional next step in the slot.
// `quiet` is for a small part of a page that shouldn't be read out by itself.
defineProps<{ title: string; text?: string; quiet?: boolean }>()
const root = useTemplateRef<HTMLElement>('root')

// Screen readers announce text that is added to a status, not a new status.
const shown = ref(false)
onMounted(() => requestAnimationFrame(() => (shown.value = true)))

// "Try again" goes away when it's used. The heading above takes its focus.
onBeforeUnmount(async () => {
  if (!root.value?.contains(document.activeElement)) return
  const section = root.value.closest('section, article')
  await nextTick()
  if (document.activeElement !== document.body) return
  const heading = section?.querySelector<HTMLElement>('h2') ?? document.querySelector<HTMLElement>('main h1')
  if (!heading) return
  heading.tabIndex = -1
  heading.focus({ preventScroll: true })
})
</script>

<template>
  <div ref="root" class="grid justify-items-start gap-3 rounded border border-hair p-6">
    <div :role="quiet ? undefined : 'status'" class="grid gap-3">
      <template v-if="quiet || shown">
        <p class="text-lg font-bold">{{ title }}</p>
        <p v-if="text" class="max-w-prose text-muted">{{ text }}</p>
      </template>
    </div>
    <slot />
  </div>
</template>
