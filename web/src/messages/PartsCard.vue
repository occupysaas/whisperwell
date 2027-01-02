<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import ControlView from './ControlView.vue'
import MessageContent from './MessageContent.vue'
import { carryOver, clickOf, keyOf, severalIn, startOf, type Control, type Part } from './parts'

// A message from a program for Slack, with its texts and what can be clicked between them.
// The program answers a click by changing the message, which comes as an event. A form of such
// a program looks the same and has fields too, which are sent together by whoever shows it.
const props = defineProps<{ message?: number; view?: number; parts: readonly Part[]; me: number; words?: readonly string[]; open: boolean; errors?: Record<string, string> }>()
const { t } = useI18n()
const chosen = ref(startOf(props.parts))
const problem = ref<string>()
const busy = ref<string>()
let start = startOf(props.parts)
watch(() => JSON.stringify(props.parts), () => {
  const next = startOf(props.parts)
  chosen.value = props.view ? carryOver(start, chosen.value, props.parts) : next
  start = next
  // A button may mean something else now.
  for (const key of later.keys()) if (!(key in next)) later.delete(key)
  problem.value = undefined
  asking.value = false // the question may be about something else now
})

const asked = ref<{ control: Control; values: string[] }>()
const asking = ref(false)
const dirty = computed(() => JSON.stringify(chosen.value) !== JSON.stringify(start))
defineExpose({ chosen, dirty })
async function find(control: Control, text: string) {
  const { data } = await api.POST('/whisperwell/1/slack-options', { body: { messageId: props.message, viewId: props.view, block: control.block, action: control.action, text } }).catch(() => ({ data: undefined }))
  return data?.options
}
const grouped = (c: Control) => c.kind === 'checkboxes' || c.kind === 'multi_static_select' || /(users|channels|conversations|external)_select$/.test(c.kind)
function use(control: Control, values: string[]) {
  const written = control.kind.endsWith('_input')
  // Only what the program hears at once has a question first.
  const silent = control.field && (!control.field.tells || written)
  if (control.field && (silent || !control.confirm)) chosen.value[keyOf(control)] = values
  if (silent) return
  tell(control, values)
}
// What someone clicks while the program is busy is told afterwards, each control once.
const later = new Map<string, { control: Control; values: string[]; before?: string[] }>()
function tell(control: Control, values: string[]) {
  if (!control.confirm) return void send(control, values)
  asked.value = { control, values }
  asking.value = true
}
function accept() {
  asking.value = false
  const { control, values } = asked.value!
  const url = control.url ?? control.options?.find((o) => o.value === values[0])?.url
  if (url) window.open(url, '_blank', 'noopener,noreferrer')
  void send(control, values)
}
async function send(control: Control, values: string[], before = chosen.value[keyOf(control)]) {
  const key = keyOf(control)
  if (busy.value !== undefined) {
    if (busy.value === key && !before) return // the same button twice
    later.set(key, { control, values, before: later.get(key)?.before ?? before })
    if (before) chosen.value[key] = values
    return
  }
  busy.value = key
  problem.value = undefined
  if (before) chosen.value[key] = values
  const body = clickOf(control, values, chosen.value)
  const status = await (props.view
    ? api.POST('/whisperwell/1/views/{viewId}/actions', { params: { path: { viewId: props.view } }, body })
    : api.POST('/whisperwell/1/messages/{messageId}/actions', { params: { path: { messageId: props.message! } }, body }))
    .then(({ response }) => response.status, () => 0)
  busy.value = undefined
  const [next] = later
  if (next) {
    later.delete(next[0])
    return send(next[1].control, next[1].values, next[1].before)
  }
  // A link has opened anyway.
  if (status === 204 || control.url) return
  if (before && !control.field && !severalIn(control)) chosen.value[key] = before
  problem.value = t({ 400: control.field ? 'parts.invalid' : 'parts.gone', 403: 'parts.gone', 404: 'parts.gone', 409: 'parts.deaf', 504: 'parts.silent' }[status] ?? 'error.connection')
}
</script>

<template>
  <div class="grid min-w-0 gap-2">
    <template v-for="(p, i) in parts" :key="i">
      <MessageContent v-if="p.html" :html="p.html" :me="me" :words="words" />
      <template v-else-if="p.controls?.[0]?.field">
        <div v-for="c in p.controls" :key="keyOf(c)">
          <div v-if="grouped(c)" class="grid min-w-0 gap-1 pb-4">
            <p v-if="c.kind !== 'checkboxes' && c.kind !== 'multi_static_select'" aria-hidden="true" class="font-bold"><bdi>{{ c.field!.name }}</bdi></p>
            <ControlView :control="c" :chosen="chosen[keyOf(c)] ?? []" :disabled="!open" :busy="busy === keyOf(c)" :find="(text) => find(c, text)" @use="use(c, $event)" />
            <p v-if="c.field!.hint" class="text-sm text-muted">{{ c.field!.hint }}</p>
            <p role="alert" class="text-sm font-bold text-accent empty:hidden">{{ errors?.[c.block] }}</p>
          </div>
          <FormField v-else :label="c.field!.optional ? t('parts.optional', { name: c.field!.name }) : c.field!.name" :hint="c.field!.hint" :error="errors?.[c.block]">
            <ControlView :control="c" :chosen="chosen[keyOf(c)] ?? []" :disabled="!open" :busy="busy === keyOf(c)" :find="(text) => find(c, text)" @use="use(c, $event)" @written="c.field!.tells && tell(c, chosen[keyOf(c)] ?? [])" />
          </FormField>
        </div>
      </template>
      <div v-else-if="p.controls" class="flex min-w-0 flex-wrap items-start gap-2">
        <ControlView v-for="c in p.controls" :key="keyOf(c)" :control="c" :chosen="chosen[keyOf(c)] ?? []" :disabled="!open" :busy="busy === keyOf(c)" :find="(text) => find(c, text)" @use="use(c, $event)" />
      </div>
    </template>
    <p role="alert" class="font-bold text-accent empty:hidden">{{ problem }}</p>
    <AppDialog v-if="asked" v-model:open="asking" :title="asked.control.confirm!.title || t('parts.sure')">
      <p class="whitespace-pre-wrap wrap-anywhere" dir="auto">{{ asked.control.confirm!.text }}</p>
      <template #footer="{ close }">
        <AppButton :variant="asked.control.confirm!.style === 'danger' ? 'danger' : 'primary'" @click="accept"><bdi>{{ asked.control.confirm!.yes || t('parts.yes') }}</bdi></AppButton>
        <AppButton @click="close"><bdi>{{ asked.control.confirm!.no || t('action.cancel') }}</bdi></AppButton>
      </template>
    </AppDialog>
  </div>
</template>
