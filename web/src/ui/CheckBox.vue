<script setup lang="ts">
import { onUpdated, useId, useTemplateRef } from 'vue'

/** `named` are the ids of a table's headings, which name the box instead of a label beside it. */
defineProps<{ label?: string; named?: string; hint?: string; disabled?: boolean }>()
const checked = defineModel<boolean>({ required: true })
const id = useId()
const box = useTemplateRef<HTMLInputElement>('box')
// A click changes the box itself. If the page doesn't take that, it goes back.
const settle = () => { if (box.value) box.value.checked = checked.value }
onUpdated(settle)
</script>

<template>
  <label class="flex min-h-11 items-start gap-3 py-2 wrap-anywhere" :class="{ 'justify-center': named }">
    <input ref="box" v-model="checked" type="checkbox" :disabled="disabled" :aria-labelledby="named ?? id" :aria-describedby="hint ? id + '-hint' : undefined" class="mt-0.5 size-5 shrink-0 accent-accent" />
    <span v-if="!named">
      <span :id="id" class="font-bold"><slot>{{ label }}</slot></span>
      <span v-if="hint" :id="id + '-hint'" class="block text-sm text-muted">{{ hint }}</span>
    </span>
  </label>
</template>
