<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { focusError } from '../app/focus'
import { useLiveStore } from '../live/live'
import PersonPicture from '../people/PersonPicture.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FileButton from '../ui/FileButton.vue'
import FormField from '../ui/FormField.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import BotKey from './BotKey.vue'
import { kindName, kinds, mayMake, shortName, type Bot } from './bots'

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
const apiKey = ref('')
const busy = ref(false)
const result = useTemplateRef<HTMLElement>('result')
/** As the list has it now. */
const current = computed(() => props.bots?.find((b) => b.user_id === bot.value?.user_id) ?? bot.value)
const options = computed(() => mayMake(live).map((k) => ({ value: String(k), label: t(kindName(k)) })))
const title = computed(() => (apiKey.value && bot.value ? bot.value.full_name : t({ create: 'bots.create', edit: 'bots.edit', key: 'bots.newKey' }[task.value])))
// While the server makes a key, too: nobody sees it who leaves then, and the old one has ended.
const dirty = computed(() => !apiKey.value && (busy.value || task.value !== 'key' && name.value !== (bot.value?.full_name ?? '')))
// Turning a bot off ends its key.
watch(() => current.value?.is_active, (active) => { if (apiKey.value && !active) close() })

function begin(what: typeof task.value, of?: Bot) {
  if (busy.value) return
  task.value = what
  bot.value = of
  name.value = of?.full_name ?? ''
  kind.value = options.value[0]?.value ?? ''
  nameError.value = problem.value = done.value = apiKey.value = ''
  open.value = true
}
defineExpose({ begin })
function close() {
  open.value = false
  apiKey.value = ''
  emit('closed')
}

/** Shows a new key, also when the dialog was closed meanwhile: an old one has ended already. */
async function show(key: string) {
  apiKey.value = key
  open.value = true
  // The button that had the focus is gone.
  await nextTick()
  const first = result.value?.querySelector<HTMLInputElement>(bot.value?.bot_type === kinds.webhook ? 'select' : '[data-key]')
  first?.focus()
  first?.select?.()
}
async function make() {
  const values = { full_name: name.value.trim(), bot_type: Number(kind.value) }
  const short = shortName(name.value)
  const send = (short_name: string) => zulip('post', '/bots', { values: { ...values, short_name } })
  let made
  try {
    made = await send(short)
  } catch (error) {
    if (!(error instanceof ZulipError) || !/^Email .*in use/.test(error.message)) throw error
    made = await send(`${short}-${Math.random().toString(36).slice(2, 7)}`)
  }
  const answer = made as unknown as { user_id: number; api_key: string }
  const { user } = await zulip('get', '/users/{user_id}', { path: { user_id: answer.user_id } }).catch(() => ({ user: undefined }))
  bot.value = { bot_owner_id: live.me, is_active: true, role: 400, email: '', ...values, ...user as object, user_id: answer.user_id }
  await show(answer.api_key)
}
async function submit() {
  if (busy.value) return
  nameError.value = problem.value = done.value = ''
  if (task.value !== 'key' && !name.value.trim()) {
    nameError.value = t('people.nameError')
    return focusError('#bot-form')
  }
  busy.value = true
  try {
    const path = { bot_id: bot.value?.user_id ?? 0 }
    if (task.value === 'create') await make()
    else if (task.value === 'key') await show((await zulip('post', '/bots/{bot_id}/api_key/regenerate', { path }) as unknown as { api_key: string }).api_key)
    else {
      if (name.value.trim() !== bot.value?.full_name) await zulip('patch', '/bots/{bot_id}', { path, values: { full_name: name.value.trim() } })
      close()
    }
    emit('saved')
  } catch (error) {
    const said = error instanceof ZulipError ? error.message : ''
    if (/^Name .*in use/.test(said)) nameError.value = t('bots.nameTaken')
    else if (task.value !== 'key' && error instanceof ZulipError && error.status === 400 && /name|character/i.test(said)) nameError.value = t('people.nameWrong')
    else problem.value = t('error.save')
    if (nameError.value) void focusError('#bot-form')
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
    <div v-if="apiKey && current" ref="result"><BotKey :bot="current" :api-key="apiKey" /></div>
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
      </form>
    </template>
    <div role="alert"><p v-if="problem" class="mt-3 font-bold text-accent">{{ problem }}</p></div>
    <template #footer="{ close: ask }">
      <AppButton v-if="apiKey" variant="primary" @click="close">{{ t('action.close') }}</AppButton>
      <template v-else>
        <AppButton @click="ask">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="bot-form" variant="primary" :busy="busy">{{ t({ create: 'bots.create', edit: 'action.save', key: 'bots.newKey' }[task]) }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
