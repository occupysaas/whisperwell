<script setup lang="ts" generic="T extends string">
import { nextTick, ref, useTemplateRef } from 'vue'
import { sameText } from '../i18n'
import AppIcon, { type IconName } from './AppIcon.vue'
import IconButton from './IconButton.vue'

// A button that opens a list with one current choice. Without a model, the
// list holds actions, and `choose` says which one was used.
const props = defineProps<{ icon: IconName; label: string; text?: string; options: readonly { value: T; label: string; lang?: string }[]; modelValue?: T }>()
const emit = defineEmits<{ 'update:modelValue': [value: T]; choose: [value: T] }>()
const open = ref(false)
/** Opens above the button, if there is more room. */
const up = ref(false)
const root = useTemplateRef<HTMLElement>('root')
const button = useTemplateRef('button')

const items = () => [...(root.value?.querySelectorAll<HTMLElement>('[role^=menuitem]') ?? [])]
async function show() {
  up.value = root.value!.getBoundingClientRect().bottom > innerHeight * 0.65
  open.value = true
  await nextTick()
  items()[Math.max(0, props.options.findIndex((o) => o.value === props.modelValue))]?.focus()
}
function hide() {
  open.value = false
  button.value?.focus()
}
function choose(value: T) {
  // First, so that a dialog can give the focus back to the button.
  hide()
  if (props.modelValue === undefined) emit('choose', value)
  else emit('update:modelValue', value)
}
// Letters typed within a second move to the next name that starts with them.
let typed = ''
let last = 0
function find(event: KeyboardEvent, all: HTMLElement[], at: number) {
  if (event.key.length !== 1 || event.key === ' ' || event.ctrlKey || event.metaKey || event.altKey) return -1
  typed = event.timeStamp - last < 1000 ? typed + event.key : event.key
  last = event.timeStamp
  const start = typed.length === 1 ? at + 1 : at
  const names = all.map((_, i) => (start + i) % all.length)
  return names.find((i) => sameText([...all[i]!.innerText.trim()].slice(0, [...typed].length).join(''), typed)) ?? -1
}
function move(event: KeyboardEvent) {
  const all = items()
  const at = all.indexOf(document.activeElement as HTMLElement)
  const to = { ArrowDown: (at + 1) % all.length, ArrowUp: (at - 1 + all.length) % all.length, Home: 0, End: all.length - 1 }[event.key] ?? find(event, all, at)
  if (to < 0) return
  event.preventDefault()
  all[to]?.focus()
}
function onFocusOut(event: FocusEvent) {
  if (!root.value?.contains(event.relatedTarget as Node | null)) open.value = false
}
</script>

<template>
  <div ref="root" class="relative flex" @focusout="onFocusOut" @keydown.esc="open && hide()">
    <IconButton ref="button" :icon="icon" :label="label" :text="text" aria-haspopup="menu" :aria-expanded="open" @mousedown.prevent @click="open ? hide() : show()" />
    <div
      v-if="open"
      role="menu"
      :aria-label="label"
      :class="up ? 'bottom-full mb-1' : 'top-full mt-1'"
      class="absolute end-0 z-10 grid max-h-[70dvh] overflow-y-auto w-max max-w-[calc(100vw-2rem)] min-w-48 rounded border border-rule bg-bg p-1 text-ink shadow-lg"
      @keydown="move"
    >
      <button
        v-for="o in options"
        :key="o.value"
        type="button"
        :role="modelValue === undefined ? 'menuitem' : 'menuitemradio'"
        tabindex="-1"
        :aria-checked="modelValue === undefined ? undefined : o.value === modelValue"
        :lang="o.lang"
        class="flex min-h-11 cursor-pointer items-center gap-2 rounded px-3 text-start hover:bg-tag aria-checked:font-bold"
        @click="choose(o.value)"
      >
        <AppIcon v-if="modelValue !== undefined" name="check" :class="o.value === modelValue ? 'text-selected-ink' : 'invisible'" />{{ o.label }}
      </button>
    </div>
  </div>
</template>
