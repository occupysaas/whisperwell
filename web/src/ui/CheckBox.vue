<script setup lang="ts">
import { onUpdated, useId, useTemplateRef } from 'vue'

defineProps<{ label: string; hint?: string; disabled?: boolean }>()
const checked = defineModel<boolean>({ required: true })
const id = useId()
const box = useTemplateRef<HTMLInputElement>('box')
// A click changes the box itself. If the page doesn't take that, it goes back.
const settle = () => { if (box.value) box.value.checked = checked.value }
onUpdated(settle)
</script>

<template>
  <label class="flex min-h-11 items-start gap-3 py-2 wrap-anywhere">
    <input ref="box" v-model="checked" type="checkbox" :disabled="disabled" :aria-labelledby="id" :aria-describedby="hint ? id + '-hint' : undefined" class="mt-0.5 size-5 shrink-0 accent-accent" />
    <span>
      <span :id="id" class="font-bold"><slot>{{ label }}</slot></span>
      <span v-if="hint" :id="id + '-hint'" class="block text-sm text-muted">{{ hint }}</span>
    </span>
  </label>
</template>
