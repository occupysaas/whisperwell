<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TextInput from '../ui/TextInput.vue'
import type { Bot } from './bots'

// Lets a program made for Slack hear what happens where a bot is. Its keys are shown here
// once, when this is turned on.
const emit = defineEmits<{ closed: [] }>()
const { t } = useI18n()
const open = ref(false)
const bot = ref<Bot>()
const state = ref<'loading' | 'unknown' | 'off' | 'on' | 'ending'>('loading')
const possible = ref<string[]>([])
const address = ref('')
const events = ref<string[]>([])
const saved = ref('')
const keys = ref<{ value: string; label: string; hint: string }[]>([])
const addressError = ref('')
const problem = ref('')
const busy = ref(false)
const copied = ref('')
const form = useTemplateRef<HTMLElement>('form')
const canCopy = !!navigator.clipboard // only on HTTPS and on this computer
const now = () => JSON.stringify([address.value.trim(), [...events.value].sort()])
const dirty = computed(() => busy.value || state.value === 'on' && now() !== saved.value)
const said = computed(() => {
  const one = keys.value.find((k) => k.value === copied.value)
  return one ? `${t('tokens.copied')}: ${t(one.label)}` : ''
})
/** What most programs listen for. */
const usual = 'app_mention message.channels message.groups message.im'.split(' ')
let opened = 0
const params = () => ({ params: { path: { botId: bot.value!.user_id } } })

type App = NonNullable<Awaited<ReturnType<typeof fetchApp>>['data']>
const fetchApp = () => api.GET('/whisperwell/1/bots/{botId}/slack', params())
function take(app: App) {
  possible.value = app.possible
  address.value = app.address ?? ''
  events.value = [...app.events]
  saved.value = now()
  state.value = 'on'
}
function begin(of: Bot) {
  if (busy.value) return
  bot.value = of
  keys.value = []
  addressError.value = problem.value = copied.value = ''
  open.value = true
  void look()
}
defineExpose({ begin })
async function look() {
  const mine = ++opened
  state.value = 'loading'
  const { data, response } = await fetchApp().catch(() => ({ data: undefined, response: undefined }))
  if (mine !== opened) return
  if (data) take(data)
  else state.value = response?.status === 404 ? 'off' : 'unknown'
}
function close() {
  // Keys that are on their way must be seen: the server doesn't show them again.
  if (busy.value) return
  opened++
  open.value = false
  keys.value = []
  emit('closed')
}
async function work(what: () => Promise<boolean>) {
  if (busy.value) return
  busy.value = true
  addressError.value = problem.value = ''
  const ok = await what().catch(() => false)
  busy.value = false
  if (!ok && !addressError.value) problem.value = t('error.save')
  if (addressError.value) void focusError(form.value)
  return ok
}
const turnOn = () => work(async () => {
  const { data, response } = await api.POST('/whisperwell/1/bots/{botId}/slack', { ...params(), body: { events: usual } })
  if (response.status === 409) void look() // someone else turned it on
  if (!data) return false
  take(data)
  keys.value = [
    { value: data.signingSecret ?? '', label: 'bots.secret', hint: 'bots.slackSecretHint' },
    { value: data.appToken ?? '', label: 'bots.slackToken', hint: 'bots.slackTokenHint' },
  ]
  // The button that had the focus is gone.
  await nextTick()
  form.value?.querySelector<HTMLInputElement>('[data-key]')?.select()
  return true
})
async function save() {
  const to = address.value.trim()
  const ok = await work(async () => {
    const { data, error } = await api.PUT('/whisperwell/1/bots/{botId}/slack', { ...params(), body: { ...(to ? { address: to } : {}), events: events.value } })
    const wrong = error?.errors?.address
    if (wrong) addressError.value = t(wrong.startsWith('The address has') ? 'bots.serviceWrong' : 'bots.slackUnconfirmed')
    return !!data
  })
  if (ok) close()
}
async function turnOff() {
  if (await work(async () => (await api.DELETE('/whisperwell/1/bots/{botId}/slack', params())).response.ok)) close()
}
const choose = (name: string, on: boolean) => { events.value = on ? [...events.value, name] : events.value.filter((e) => e !== name) }
async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = text
  } catch {
    // Not allowed. The text can still be selected.
  }
}
</script>

<template>
  <AppDialog :open="open" :title="t('bots.slack')" :dirty="dirty" @update:open="close">
    <p class="mb-4 wrap-anywhere"><bdi class="font-bold">{{ bot?.full_name }}</bdi></p>
    <LoadingSpinner v-if="state === 'loading'" />
    <div v-else-if="state === 'unknown'" role="alert" class="flex flex-wrap items-center gap-4">
      <p class="font-bold text-accent">{{ t('error.text') }}</p>
      <AppButton @click="look">{{ t('error.retry') }}</AppButton>
    </div>
    <p v-else-if="state === 'off'">{{ t('bots.slackText') }}</p>
    <p v-else-if="state === 'ending'">{{ t('bots.slackEndText') }}</p>
    <form v-else id="slack-form" ref="form" class="grid gap-4" novalidate @submit.prevent="save">
      <FormRow v-for="one in keys" :key="one.label">
        <FormField :label="t(one.label)" :hint="t(one.hint)"><TextInput data-key :model-value="one.value" readonly dir="ltr" /></FormField>
        <FormActions v-if="canCopy"><AppButton :aria-label="`${copied === one.value ? t('tokens.copied') : t('tokens.copy')}: ${t(one.label)}`" @click="copy(one.value)">{{ copied === one.value ? t('tokens.copied') : t('tokens.copy') }}</AppButton></FormActions>
      </FormRow>
      <p role="status" class="sr-only">{{ said }}</p>
      <FormField :label="t('bots.slackAddress')" :hint="t('bots.slackAddressHint')" :error="addressError"><TextInput v-model="address" type="url" autocomplete="off" maxlength="2000" dir="ltr" /></FormField>
      <fieldset class="min-w-0">
        <legend class="font-bold">{{ t('bots.slackEvents') }}</legend>
        <!-- Slack's own names, as the program's instructions have them. -->
        <div class="grid sm:grid-cols-2">
          <CheckBox v-for="name in possible" :key="name" :model-value="events.includes(name)" @update:model-value="choose(name, $event)"><bdi dir="ltr" lang="en" class="font-normal">{{ name }}</bdi></CheckBox>
        </div>
      </fieldset>
    </form>
    <div role="alert"><p v-if="problem" class="mt-3 font-bold text-accent">{{ problem }}</p></div>
    <template #footer="{ close: ask }">
      <AppButton v-if="state === 'ending'" :disabled="busy" @click="state = 'on'">{{ t('action.cancel') }}</AppButton>
      <!-- Keys that were made stay. -->
      <AppButton v-else @click="ask">{{ t(keys.length && !dirty ? 'action.close' : 'action.cancel') }}</AppButton>
      <AppButton v-if="state === 'on'" :disabled="busy" @click="state = 'ending'">{{ t('bots.slackEnd') }}</AppButton>
      <AppButton v-if="state === 'off'" variant="primary" :busy="busy" @click="turnOn">{{ t('notifications.turnOn') }}</AppButton>
      <AppButton v-else-if="state === 'on'" type="submit" form="slack-form" variant="primary" :busy="busy">{{ t('action.save') }}</AppButton>
      <AppButton v-else-if="state === 'ending'" variant="danger" :busy="busy" @click="turnOff">{{ t('bots.slackEnd') }}</AppButton>
    </template>
  </AppDialog>
</template>
