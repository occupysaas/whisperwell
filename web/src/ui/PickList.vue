<script setup lang="ts" generic="T extends { key: string; name: string; about?: string; picture?: string }">
import { computed, ref, useId, useTemplateRef, watch } from 'vue'
import { controlClass } from './field'

// A field with a list below it that is always there. The arrows choose, and Enter or
// a click takes the choice.
const props = defineProps<{ label: string; options: readonly T[]; none: string }>()
const text = defineModel<string>({ required: true })
const emit = defineEmits<{ pick: [option: T] }>()
const id = useId()
const list = useTemplateRef<HTMLElement>('list')
// By its key, as the options can change while someone looks at them.
const chosen = ref<string>()
const at = computed(() => Math.max(0, props.options.findIndex((o) => o.key === chosen.value)))
watch(text, () => (chosen.value = undefined))
watch(at, (i) => list.value?.children[i]?.scrollIntoView({ block: 'nearest' }), { flush: 'post' })

function onKey(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  const n = props.options.length
  const to = { ArrowDown: at.value + 1, ArrowUp: at.value - 1 }[event.key]
  if (to !== undefined && n) chosen.value = props.options[(to + n) % n]!.key
  else if (event.key === 'Enter' && props.options[at.value]) emit('pick', props.options[at.value]!)
  else return
  event.preventDefault()
}
</script>

<template>
  <label :for="`${id}-field`" class="mb-1 block font-bold">{{ label }}</label>
  <input :id="`${id}-field`" v-model="text" type="text" role="combobox" autocomplete="off" spellcheck="false" aria-expanded="true" aria-autocomplete="list" :aria-controls="`${id}-list`" :aria-activedescendant="options[at] ? `${id}-${at}` : undefined" :class="controlClass" @keydown="onKey" />
  <div :id="`${id}-list`" ref="list" role="listbox" :aria-label="label" class="mt-2 max-h-[50dvh] overflow-y-auto">
    <div v-for="(o, i) in options" :id="`${id}-${i}`" :key="o.key" role="option" :aria-selected="i === at" class="flex min-h-11 cursor-pointer items-center gap-3 rounded px-3 hover:bg-tag aria-selected:bg-selected aria-selected:text-selected-ink" @click="emit('pick', o)">
      <img v-if="o.picture" :src="o.picture" alt="" class="size-6 object-contain" /><bdi class="min-w-0 wrap-anywhere">{{ o.name }}</bdi><bdi v-if="o.about" class="ms-auto max-w-1/2 shrink-0 truncate text-sm">{{ o.about }}</bdi>
    </div>
  </div>
  <p role="status" class="px-3 text-muted">{{ options.length ? '' : none }}</p>
</template>
