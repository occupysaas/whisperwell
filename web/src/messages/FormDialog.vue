<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { focusError } from '../app/focus'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import { missing, type Chosen, type Part } from './parts'
import PartsCard from './PartsCard.vue'
import { forms, showForm, type Form } from './programs'

// A form that a bot opened after a click. Its name stands above, which the program can't
// change, so that nobody takes it for a question of Whisperwell itself.
const { t } = useI18n()
const live = useLiveStore()
const form = computed(() => forms.value.at(-1))
// These stay while the dialog closes. Forms below the top one keep what was entered.
const shown = ref<Form>()
const all = ref<Form[]>([])
const open = ref(false)
interface Card { chosen: Chosen; dirty: boolean }
const cards = useTemplateRef<Card[]>('cards')
const card = computed<Card | undefined>(() => cards.value?.[all.value.findIndex((f) => f.id === shown.value?.id)])
const root = useTemplateRef<HTMLElement>('root')
const errors = ref<Record<string, string>>({})
const problem = ref('')
const busy = ref(false)
watch(form, async (now, before) => {
  if (now) {
    shown.value = now
    all.value = forms.value
  }
  if (now?.id !== before?.id) problem.value = ''
  if (now !== before) errors.value = {}
  const was = open.value
  open.value = !!now
  if (!was || !now || now.id === before?.id) return
  await nextTick()
  ;[...root.value?.querySelectorAll<HTMLElement>('input, select, textarea, button') ?? []].find((one) => one.checkVisibility())?.focus()
}, { immediate: true })
// Closed by the person: the program may want to know, and the form below comes back.
watch(open, (is) => {
  const gone = form.value
  if (is || !gone) return
  forms.value = forms.value.filter((f) => f.id !== gone.id && !(gone.clears && f.bot === gone.bot))
  void api.POST('/whisperwell/1/views/{viewId}/close', { params: { path: { viewId: gone.id } }, body: { all: false } }).catch(() => undefined)
})

async function send() {
  const now = form.value
  if (!now || busy.value) return
  problem.value = ''
  const chosen = card.value!.chosen
  errors.value = Object.fromEntries(missing(now.parts, chosen).map((block) => [block, t('parts.needed')]))
  if (Object.keys(errors.value).length) return void focusError(root.value)
  busy.value = true
  const state = Object.entries(chosen).map(([key, values]) => {
    const [block, action] = JSON.parse(key) as [string, string]
    return { block, action, values }
  })
  const { data, response } = await api.POST('/whisperwell/1/views/{viewId}/submit', { params: { path: { viewId: now.id } }, body: { state } }).catch(() => ({ data: undefined, response: undefined }))
  busy.value = false
  if (!data) return void (problem.value = t({ 400: 'parts.invalid', 404: 'parts.gone', 409: 'parts.deaf', 429: 'parts.silent', 504: 'parts.silent' }[response?.status ?? 0] ?? 'error.connection'))
  if (data.next === 'errors') {
    errors.value = data.errors ?? {}
    return void focusError(root.value)
  }
  if (data.view) showForm({ ...data.view, parts: data.view.parts as Part[] })
  else forms.value = data.next === 'clear' ? [] : forms.value.filter((f) => f.id !== now.id)
}
</script>

<template>
  <AppDialog v-if="shown" v-model:open="open" :title="shown.title" :dirty="busy || card?.dirty">
    <form id="program-form" ref="root" novalidate @submit.prevent="send">
      <p class="mb-3 text-sm text-muted">{{ t('parts.from', { name: live.people.get(shown.bot) ?? t('messages.unknown') }) }}</p>
      <PartsCard v-for="f in all" v-show="f.id === shown.id" :key="f.id" ref="cards" :view="f.id" :parts="f.parts" :me="live.me" :errors="f.id === shown.id ? errors : undefined" open />
      <p role="alert" class="font-bold text-accent empty:hidden">{{ problem }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton v-if="shown.submit" type="submit" form="program-form" variant="primary" :busy="busy"><bdi>{{ shown.submit }}</bdi></AppButton>
      <AppButton @click="close"><bdi>{{ shown.close || t('action.cancel') }}</bdi></AppButton>
    </template>
  </AppDialog>
</template>
