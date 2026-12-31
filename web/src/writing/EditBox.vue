<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import type { Message } from '../messages/message'
import AppButton from '../ui/AppButton.vue'
import WritingArea from '../ui/WritingArea.vue'
import { inFence } from './edit'
import { useSuggestions } from './suggestions'
import { useWritingStore } from './writing'

// A message that its sender changes, in its place. The event brings the new text.
const props = defineProps<{ message: Message }>()
const { t } = useI18n()
const live = useLiveStore()
const writing = useWritingStore()
const area = useTemplateRef('area')
const edit = computed(() => writing.edits[props.message.id])
const text = computed({ get: () => edit.value?.text ?? '', set: (text) => { if (edit.value) edit.value.text = text } })
const { cursor, dismissed, token, suggestions, pick } = useSuggestions(text, area, () => props.message.stream_id !== undefined)

const length = computed(() => [...text.value.trim()].length)
const tooLong = computed(() => length.value > live.limits.text)
const busy = ref(false)
const problem = ref<'error.connection' | 'message.changedElsewhere' | 'message.notSaved'>()

async function close() {
  const { id } = props.message
  delete writing.edits[id]
  await nextTick()
  document.querySelector<HTMLElement>(`[data-message="${id}"]`)?.focus({ preventScroll: true })
}
async function hashOf(text: string) {
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))
  return [...new Uint8Array(bytes)].map((b) => b.toString(16).padStart(2, '0')).join('')
}
async function save() {
  if (busy.value || !length.value || tooLong.value || !edit.value) return
  if (text.value === edit.value.before) return close()
  busy.value = true
  problem.value = undefined
  try {
    const { id } = props.message
    let hash: string | undefined
    if (globalThis.crypto?.subtle) hash = await hashOf(edit.value.before)
    else { // browsers want https for it, so the page compares by itself
      const { message } = await zulip('get', '/messages/{message_id}', { path: { message_id: id }, values: { apply_markdown: false } })
      if ((message as unknown as Message).content !== edit.value.before) return void (problem.value = 'message.changedElsewhere')
    }
    await zulip('patch', '/messages/{message_id}', { path: { message_id: id }, values: { content: text.value, ...(hash && { prev_content_sha256: hash }) } })
    await close()
  } catch (error) {
    problem.value = !(error instanceof ZulipError) || error.status >= 500 || error.status === 429 ? 'error.connection' : error.code === 'EXPECTATION_MISMATCH' ? 'message.changedElsewhere' : 'message.notSaved'
  } finally {
    busy.value = false
  }
}
function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    return void close()
  }
  if (event.key !== 'Enter') return
  const command = (event.ctrlKey || event.metaKey) && !event.altKey
  const plain = !event.shiftKey && !event.altKey && !command
  if (!command && (!plain || !writing.enterSends || matchMedia('(pointer: coarse)').matches || inFence(text.value, area.value!.selection().start))) return
  event.preventDefault()
  void save()
}
// The buttons stay in view, also below the newest message.
const form = useTemplateRef('form')
async function show() {
  await nextTick()
  // The list first puts its own place back, in the frame in which the box grows.
  requestAnimationFrame(() => requestAnimationFrame(() => form.value?.scrollIntoView({ block: 'nearest' })))
}
watch(text, show)
onMounted(() => {
  area.value?.focus()
  void show()
})
</script>

<template>
  <form ref="form" data-editing class="scroll-my-3" :aria-label="t('message.editing')" @submit.prevent>
    <WritingArea ref="area" v-model="text" :label="t('message.editing')" :suggestions="suggestions" :count="suggestions.length ? t('compose.found', { n: suggestions.length }) : ''" @pick="pick" @dismiss="dismissed = token?.from" @cursor="cursor = $event" @key="onKey" />
    <p v-if="tooLong" role="alert" class="mt-1 text-sm font-bold text-accent">{{ t('compose.tooLong', { n: length - live.limits.text }) }}</p>
    <p v-if="problem" role="alert" class="mt-1 text-sm font-bold text-accent">{{ t(problem) }}</p>
    <div class="mt-2 flex flex-wrap justify-end gap-2">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" :disabled="busy || !length || tooLong" @click="save">{{ t('action.save') }}</AppButton>
    </div>
  </form>
</template>
