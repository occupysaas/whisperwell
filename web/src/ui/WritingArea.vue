<script setup lang="ts" generic="T extends { key: string; name: string; sign?: string; picture?: string; about?: string }">
import { nextTick, ref, useId, useTemplateRef, watch } from 'vue'
import type { Edit } from '../writing/edit'

// The field for messages. It grows with its text, and shows suggestions above it, which
// the arrows choose and Enter or Tab takes.
const props = defineProps<{ label: string; suggestions: readonly T[]; count?: string }>()
const model = defineModel<string>({ required: true })
const emit = defineEmits<{ pick: [option: T]; dismiss: []; cursor: [at: number]; key: [event: KeyboardEvent]; files: [files: File[]] }>()
const area = useTemplateRef<HTMLTextAreaElement>('area')
const list = useTemplateRef<HTMLElement>('list')
const id = useId()
const at = ref(0)
watch(() => props.suggestions.map((s) => s.key).join('\n'), () => (at.value = 0))
watch(at, (i) => list.value?.children[i]?.scrollIntoView({ block: 'nearest' }), { flush: 'post' })

function grow() {
  const e = area.value
  if (!e) return
  e.style.height = 'auto'
  e.style.height = `${e.scrollHeight + 2}px`
}
watch([model, area], grow, { flush: 'post' })

const where = () => area.value && emit('cursor', area.value.selectionStart === area.value.selectionEnd ? area.value.selectionStart : -1)
function onKey(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return // an input method has the key
  const n = props.suggestions.length
  if (n && !event.ctrlKey && !event.metaKey && !event.altKey) {
    if (event.key === 'ArrowDown') at.value = (at.value + 1) % n
    else if (event.key === 'ArrowUp') at.value = (at.value + n - 1) % n
    else if ((event.key === 'Enter' || event.key === 'Tab') && !event.shiftKey) emit('pick', props.suggestions[at.value]!)
    else if (event.key === 'Escape') emit('dismiss')
    else return
    return event.preventDefault()
  }
  emit('key', event)
}
function paste(event: ClipboardEvent) {
  const files = [...event.clipboardData?.files ?? []]
  // Office programs copy a picture of the text beside the text.
  if (!files.length || event.clipboardData?.types.includes('text/plain')) return
  event.preventDefault()
  emit('files', files)
}

/** Changes the text in a way that Ctrl+Z takes back. */
function apply(edit: Edit) {
  const e = area.value
  if (!e) return
  e.focus()
  e.setSelectionRange(edit.from, edit.to)
  // Old, but the only way that keeps what undo knows.
  const done = edit.text || edit.from !== edit.to ? document.execCommand?.(edit.text ? 'insertText' : 'delete', false, edit.text) : true
  if (!done) {
    e.setRangeText(edit.text, edit.from, edit.to, 'end')
    model.value = e.value
  }
  void nextTick(() => {
    e.setSelectionRange(edit.start, edit.end)
    where()
  })
}
const selection = () => ({ start: area.value?.selectionStart ?? model.value.length, end: area.value?.selectionEnd ?? model.value.length })
defineExpose({ apply, selection, focus: () => area.value?.focus(), grow })
</script>

<template>
  <div class="relative min-w-0">
    <ul v-if="suggestions.length" :id="`${id}-list`" ref="list" role="listbox" :aria-label="label" class="absolute inset-x-0 bottom-full z-10 mb-1 max-h-64 max-w-md overflow-y-auto rounded border border-rule bg-bg p-1 text-ink shadow-lg" @mousedown.prevent>
      <li v-for="(s, i) in suggestions" :id="`${id}-${i}`" :key="s.key" role="option" :aria-selected="i === at" class="flex min-h-11 cursor-pointer items-center gap-2 rounded px-3 hover:bg-tag aria-selected:bg-selected aria-selected:text-selected-ink" @click="emit('pick', s)">
        <span v-if="s.sign" aria-hidden="true">{{ s.sign }}</span><img v-if="s.picture" :src="s.picture" alt="" class="size-6 object-contain" /><bdi class="min-w-0 wrap-anywhere">{{ s.name }}</bdi><bdi v-if="s.about" class="ms-auto max-w-1/2 shrink-0 truncate text-sm">{{ s.about }}</bdi>
      </li>
    </ul>
    <textarea
      ref="area"
      v-model="model"
      rows="1"
      dir="auto"
      :aria-label="label"
      :placeholder="label"
      aria-autocomplete="list"
      :aria-controls="suggestions.length ? `${id}-list` : undefined"
      :aria-activedescendant="suggestions.length ? `${id}-${at}` : undefined"
      class="block max-h-[40dvh] min-h-11 w-full resize-none overflow-y-auto rounded border border-rule bg-bg px-3 py-2 text-ink placeholder:text-muted"
      @keydown="onKey"
      @keyup="where"
      @click="where"
      @input="where"
      @blur="emit('dismiss')"
      @paste="paste"
    />
    <p role="status" class="sr-only">{{ count }}</p>
  </div>
</template>
