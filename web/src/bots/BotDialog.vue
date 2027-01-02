<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { zulip, ZulipError } from '../api/zulip'
import { focusError } from '../app/focus'
import { useLiveStore } from '../live/live'
import PersonPicture from '../people/PersonPicture.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FileButton from '../ui/FileButton.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import FormField from '../ui/FormField.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import BotKey from './BotKey.vue'
import { formats, kindName, kinds, mayMake, shortName, type Bot, type Secrets } from './bots'

// Makes a bot, changes one, or makes a new key for it. A new key is shown here once.
const props = defineProps<{ bots?: readonly Bot[] }>()
const emit = defineEmits<{ saved: []; closed: [] }>()
const mostMiB = 5
const { t } = useI18n()
const live = useLiveStore()
const open = ref(false)
const task = ref<'create' | 'edit' | 'key'>('create')
const bot = ref<Bot>()
const name = ref('')
const kind = ref('')
const nameError = ref('')
const problem = ref('')
const done = ref('')
const secrets = ref<Secrets>()
// Where messages to a bot go that answers from another server.
const blank = { address: '', format: '1', command: '' }
const service = ref({ ...blank })
const saved = ref({ ...blank })
const serviceErrors = ref({ address: '', command: '' })
/** Of an existing bot, until its service is known. */
const loading = ref(false)
const unknown = ref(false)
let opened = 0
const busy = ref(false)
const result = useTemplateRef<HTMLElement>('result')
/** As the list has it now. */
const current = computed(() => props.bots?.find((b) => b.user_id === bot.value?.user_id) ?? bot.value)
const options = computed(() => mayMake(live).map((k) => ({ value: String(k), label: t(kindName(k)) })))
const title = computed(() => (secrets.value && bot.value ? bot.value.full_name : t({ create: 'bots.create', edit: 'bots.edit', key: 'bots.newKey' }[task.value])))
// While the server makes a key, too: nobody sees it who leaves then, and the old one has ended.
const outgoing = computed(() => (task.value === 'create' ? Number(kind.value) : task.value === 'edit' ? bot.value?.bot_type : 0) === kinds.outgoing)
const moved = computed(() => outgoing.value && !loading.value && !unknown.value && JSON.stringify(service.value) !== JSON.stringify(saved.value))
const dirty = computed(() => !secrets.value && (busy.value || moved.value || task.value !== 'key' && name.value !== (bot.value?.full_name ?? '')))
// Turning a bot off ends its key.
watch(() => current.value?.is_active, (active) => { if (secrets.value && !active) close() })

function begin(what: typeof task.value, of?: Bot) {
  if (busy.value) return
  task.value = what
  bot.value = of
  name.value = of?.full_name ?? ''
  kind.value = options.value[0]?.value ?? ''
  nameError.value = problem.value = done.value = ''
  serviceErrors.value = { address: '', command: '' }
  service.value = { ...blank }
  saved.value = { ...blank }
  secrets.value = undefined
  loading.value = unknown.value = false
  open.value = true
  opened++
  if (what === 'edit' && of?.bot_type === kinds.outgoing) void look(of.user_id)
}
/** Asks where the bot's messages go now. A bot from an import can have nothing there. */
async function look(id: number) {
  const mine = opened
  loading.value = true
  unknown.value = false
  try {
    const { data, response } = await api.GET('/whisperwell/1/bots/{botId}', { params: { path: { botId: id } } })
    if (!data && response.status !== 404) throw new Error('no answer')
    if (mine !== opened) return
    if (data) saved.value = { address: data.address, format: String(data.format), command: data.command ?? '' }
    service.value = { ...saved.value }
  } catch {
    if (mine === opened) unknown.value = true
  }
  if (mine === opened) loading.value = false
}
defineExpose({ begin })
function close() {
  open.value = false
  secrets.value = undefined
  emit('closed')
}

/** Shows a new key, also when the dialog was closed meanwhile: an old one has ended already. */
async function show(what: Secrets) {
  secrets.value = what
  open.value = true
  // The button that had the focus is gone.
  await nextTick()
  const first = result.value?.querySelector<HTMLInputElement>(bot.value?.bot_type === kinds.webhook ? 'select' : '[data-key]')
  first?.focus()
  first?.select?.()
}
async function make() {
  const values = { full_name: name.value.trim(), bot_type: Number(kind.value) }
  const more = outgoing.value ? { payload_url: service.value.address.trim(), interface_type: Number(service.value.format), command: service.value.command } : {}
  const short = shortName(name.value)
  const send = (short_name: string) => zulip('post', '/bots', { values: { ...values, ...more, short_name } })
  let made
  try {
    made = await send(short)
  } catch (error) {
    if (!(error instanceof ZulipError) || !/^Email .*in use/.test(error.message)) throw error
    made = await send(`${short}-${Math.random().toString(36).slice(2, 7)}`)
  }
  const answer = made as unknown as Secrets & { user_id: number }
  const { user } = await zulip('get', '/users/{user_id}', { path: { user_id: answer.user_id } }).catch(() => ({ user: undefined }))
  bot.value = { bot_owner_id: live.me, is_active: true, role: 400, email: '', ...values, ...user as object, user_id: answer.user_id }
  await show(answer)
}
async function submit() {
  if (busy.value) return
  nameError.value = problem.value = done.value = ''
  serviceErrors.value = { address: '', command: '' }
  if (task.value !== 'key' && !name.value.trim()) {
    nameError.value = t('people.nameError')
  }
  if (outgoing.value && (moved.value || task.value === 'create') && !/^https?:\/\/./i.test(service.value.address.trim())) serviceErrors.value.address = t('bots.serviceWrong')
  if (nameError.value || serviceErrors.value.address) return focusError('#bot-form')
  busy.value = true
  try {
    const path = { bot_id: bot.value?.user_id ?? 0 }
    if (task.value === 'create') await make()
    else if (task.value === 'key') await show((await zulip('post', '/bots/{bot_id}/api_key/regenerate', { path })) as unknown as Secrets)
    else {
      const values = {
        ...(name.value.trim() !== bot.value?.full_name ? { full_name: name.value.trim() } : {}),
        ...(moved.value ? { service_payload_url: service.value.address.trim(), service_interface: Number(service.value.format), command: service.value.command } : {}),
      }
      if (Object.keys(values).length) await zulip('patch', '/bots/{bot_id}', { path, values })
      close()
    }
    emit('saved')
  } catch (error) {
    const said = error instanceof ZulipError ? error.message : ''
    if (/^The address has|payload_url/.test(said)) serviceErrors.value.address = t('bots.serviceWrong')
    else if (/^This command/.test(said)) serviceErrors.value.command = t('bots.commandTaken')
    else if (/^A command/.test(said)) serviceErrors.value.command = t('bots.commandWrong')
    else if (/^Name .*in use/.test(said)) nameError.value = t('bots.nameTaken')
    else if (task.value !== 'key' && error instanceof ZulipError && error.status === 400 && /name|character/i.test(said)) nameError.value = t('people.nameWrong')
    else problem.value = t('error.save')
    if (nameError.value || serviceErrors.value.address || serviceErrors.value.command) void focusError('#bot-form')
  } finally {
    busy.value = false
  }
}
async function picture([file]: File[]) {
  if (!file || busy.value || !bot.value) return
  problem.value = done.value = ''
  if (file.size > mostMiB * 2 ** 20) return void (problem.value = t('compose.tooLarge', { size: mostMiB }))
  busy.value = true
  try {
    await zulip('patch', '/bots/{bot_id}', { path: { bot_id: bot.value.user_id }, values: { file } as object })
    done.value = t('picture.saved')
  } catch (error) {
    problem.value = t(error instanceof ZulipError && error.code === 'BAD_IMAGE' ? 'picture.unreadable' : 'error.save')
  }
  busy.value = false
}
</script>

<template>
  <AppDialog :open="open" :title="title" :dirty="dirty" @update:open="close">
    <div v-if="secrets && current" ref="result"><BotKey :bot="current" :secrets="secrets" /></div>
    <template v-else>
      <div v-if="task === 'edit' && bot" class="mb-4 flex flex-wrap items-center gap-4">
        <PersonPicture :id="bot.user_id" :name="bot.full_name" class="size-16 shrink-0 text-2xl" />
        <FileButton text accept="image/png,image/jpeg,image/gif,image/webp" :label="t('picture.choose')" :busy="busy" @files="picture" />
        <p role="status">{{ done }}</p>
      </div>
      <form id="bot-form" class="grid gap-4" novalidate @submit.prevent="submit">
        <template v-if="task === 'key'">
          <p class="wrap-anywhere"><bdi class="font-bold">{{ bot?.full_name }}</bdi></p>
          <p>{{ t('bots.newKeyText') }}</p>
        </template>
        <FormField v-else :label="t('tokens.name')" :error="nameError"><TextInput v-model="name" autocomplete="off" maxlength="100" dir="auto" /></FormField>
        <FormField v-if="task === 'create'" :label="t('fields.kind')"><SelectInput v-model="kind" :options="options" /></FormField>
        <LoadingSpinner v-if="outgoing && loading" />
        <div v-else-if="outgoing && unknown && bot" role="alert" class="flex flex-wrap items-center gap-4">
          <p class="font-bold text-accent">{{ t('error.text') }}</p>
          <AppButton @click="look(bot.user_id)">{{ t('error.retry') }}</AppButton>
        </div>
        <template v-else-if="outgoing">
          <FormField :label="t('bots.service')" :hint="t('bots.serviceHint')" :error="serviceErrors.address"><TextInput v-model="service.address" type="url" autocomplete="off" maxlength="2000" dir="ltr" /></FormField>
          <FormField :label="t('bots.format')"><SelectInput v-model="service.format" :options="formats" /></FormField>
          <FormField :label="t('bots.command')" :hint="t('bots.commandHint')" :error="serviceErrors.command"><TextInput v-model="service.command" autocomplete="off" autocapitalize="off" maxlength="33" dir="ltr" /></FormField>
        </template>
      </form>
    </template>
    <div role="alert"><p v-if="problem" class="mt-3 font-bold text-accent">{{ problem }}</p></div>
    <template #footer="{ close: ask }">
      <AppButton v-if="secrets" variant="primary" @click="close">{{ t('action.close') }}</AppButton>
      <template v-else>
        <AppButton @click="ask">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="bot-form" variant="primary" :busy="busy" :disabled="loading">{{ t({ create: 'bots.create', edit: 'action.save', key: 'bots.newKey' }[task]) }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
