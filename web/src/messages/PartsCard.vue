<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import ControlView from './ControlView.vue'
import MessageContent from './MessageContent.vue'
import { clickOf, keyOf, severalIn, startOf, type Control, type Part } from './parts'

// A message from a program for Slack, with its texts and what can be clicked between them.
// The program answers a click by changing the message, which comes as an event.
const props = defineProps<{ message: number; parts: readonly Part[]; me: number; words?: readonly string[]; open: boolean }>()
const { t } = useI18n()
const chosen = ref(startOf(props.parts))
const problem = ref<string>()
const busy = ref<string>()
watch(() => JSON.stringify(props.parts), () => {
  chosen.value = startOf(props.parts)
  problem.value = undefined
})

const asked = ref<{ control: Control; values: string[] }>()
const asking = ref(false)
function use(control: Control, values: string[]) {
  if (busy.value !== undefined) return
  if (!control.confirm) return void send(control, values)
  asked.value = { control, values }
  asking.value = true
}
function accept() {
  asking.value = false
  void send(asked.value!.control, asked.value!.values)
}
async function send(control: Control, values: string[]) {
  const key = keyOf(control)
  const before = chosen.value[key]
  busy.value = key
  problem.value = undefined
  if (before) chosen.value[key] = values
  const status = await api.POST('/whisperwell/1/messages/{messageId}/actions', { params: { path: { messageId: props.message } }, body: clickOf(control, values, chosen.value) })
    .then(({ response }) => response.status, () => 0)
  busy.value = undefined
  // A link has opened anyway.
  if (status === 204 || control.url) return
  if (before && !severalIn(control)) chosen.value[key] = before
  problem.value = t({ 400: 'parts.gone', 403: 'parts.gone', 404: 'parts.gone', 409: 'parts.deaf', 504: 'parts.silent' }[status] ?? 'error.connection')
}
</script>

<template>
  <div class="grid min-w-0 gap-2">
    <template v-for="(p, i) in parts" :key="i">
      <MessageContent v-if="p.html" :html="p.html" :me="me" :words="words" />
      <div v-else-if="p.controls" class="flex min-w-0 flex-wrap items-start gap-2">
        <ControlView v-for="c in p.controls" :key="keyOf(c)" :control="c" :chosen="chosen[keyOf(c)] ?? []" :disabled="!open" :busy="busy === keyOf(c)" @use="use(c, $event)" />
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
