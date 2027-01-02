<script setup lang="ts">
import { nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import { zulip, ZulipError } from '../api/zulip'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import type { View } from '../messages/addresses'
import MessageContent from '../messages/MessageContent.vue'
import { useNames } from '../navigation/names'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import type { Reminder, Scheduled } from './scheduled'
import ScheduleDialog from './ScheduleDialog.vue'

// What someone wants to send later.
const { t } = useI18n()
const live = useLiveStore()
const router = useRouter()
const route = useRoute()
const { topicName, peopleName, address } = useNames()
const { formatSoon } = useDates()
const root = useTemplateRef<HTMLElement>('root')
const nameOf = (view: View) => (view.kind === 'direct' ? peopleName(view.people) : `${live.channels.get(view.channel)?.name ?? t('schedule.unknown')}, ${topicName(view.topic!)}`)

/** The one whose button was used, and what went wrong with it. */
const used = ref<number>()
const busy = ref(false)
const problem = ref<string>()
const explain = (error: unknown) => {
  if (!(error instanceof ZulipError) || error.status >= 500 || error.status === 401) return t('error.connection')
  return error.status === 404 ? t('schedule.gone') : error.message
}
const path = (id: number) => ({ path: { scheduled_message_id: id } })

const changing = ref(false)
const before = ref<Scheduled>()
function change(one: Scheduled) {
  before.value = one
  problem.value = undefined
  changing.value = true
}
async function save(at: number, text: string) {
  const { id, text: old, at: time, failed } = before.value!
  try {
    if (text !== old || at !== time || failed) await zulip('patch', '/scheduled_messages/{scheduled_message_id}', { ...path(id), values: { ...(text !== old && { content: text }), ...((at !== time || failed) && { scheduled_delivery_timestamp: at }) } })
  } catch (error) {
    return explain(error)
  }
}

async function use(one: { id: number }, action: () => Promise<void>) {
  if (busy.value) return
  used.value = one.id
  problem.value = undefined
  busy.value = true
  try {
    await action()
  } catch (error) {
    problem.value = explain(error)
  } finally {
    busy.value = false
  }
}
// The server sends it and takes it off the list in one step. A refused one stays.
const sendNow = (one: Scheduled) => use(one, async () => {
  const { error, response } = await api.POST('/whisperwell/1/scheduled/{scheduledId}/send', { params: { path: { scheduledId: one.id } } })
  if (!response.ok) problem.value = response.status === 404 ? t('schedule.gone') : response.status < 500 && response.status !== 401 && error?.errorMessages[0] ? `${t('compose.refused')} ${error.errorMessages[0]}` : t('error.connection')
  else if (route.path === '/scheduled') await router.push(address(one.view))
})

const doomed = ref<Scheduled>()
const doomedReminder = ref<Reminder>()
const remove = (one: Scheduled) => use(one, async () => {
  await zulip('delete', '/scheduled_messages/{scheduled_message_id}', path(one.id))
  doomed.value = undefined
})
// A button that has the focus goes with its message, when that is sent or deleted here or
// elsewhere. A dialog that was opened from it gives the focus back to nothing.
let within = false
watch([doomed, doomedReminder, changing, () => live.scheduled, () => live.reminders], async () => {
  await nextTick()
  await nextTick() // a dialog closes one later
  if (!within || document.activeElement !== document.body) return
  within = false
  root.value?.querySelector('h1')?.focus({ preventScroll: true })
})
async function forget(one: Reminder) {
  if (busy.value) return
  busy.value = true
  problem.value = undefined
  try {
    await zulip('delete', '/reminders/{reminder_id}', { path: { reminder_id: one.id } })
    doomedReminder.value = undefined
  } catch (error) {
    problem.value = error instanceof ZulipError && error.status === 404 ? t('reminder.gone') : explain(error)
  } finally {
    busy.value = false
  }
}
function askReminder(one: Reminder) {
  problem.value = undefined
  used.value = undefined
  doomedReminder.value = one
}
function ask(one: Scheduled) {
  problem.value = undefined
  doomed.value = one
}
</script>

<template>
  <div ref="root" class="mx-auto max-w-3xl">
    <PageHeader :title="t('schedule.title')" />
    <LoadingSpinner v-if="!live.ready" />
    <EmptyState v-else-if="!live.scheduled.length && !live.reminders.length" quiet :title="t('schedule.empty')" :text="t('schedule.how')" />
    <ul v-if="live.scheduled.length" class="grid gap-4" @focusin="within = true">
      <li v-for="one in live.scheduled" :key="one.id" class="grid gap-2 rounded border border-hair p-4">
        <div>
          <h2 class="text-base tracking-normal normal-case"><RouterLink :to="address(one.view)" class="inline-flex min-h-11 items-center hover:underline"><bdi class="wrap-anywhere">{{ nameOf(one.view) }}</bdi></RouterLink></h2>
          <p class="text-muted">{{ formatSoon(one.at) }}</p>
        </div>
        <p v-if="one.failed" class="font-bold text-accent">{{ t('schedule.failed') }}</p>
        <MessageContent :me="live.me" :html="one.html" />
        <p v-if="problem && used === one.id && !doomed" role="alert" class="font-bold wrap-anywhere text-accent">{{ problem }}</p>
        <div class="flex flex-wrap gap-2">
          <AppButton :aria-label="`${t('message.edit')}: ${nameOf(one.view)}`" @click="change(one)">{{ t('message.edit') }}</AppButton>
          <AppButton :disabled="busy" :aria-label="`${t('schedule.now')}: ${nameOf(one.view)}`" @click="sendNow(one)">{{ t('schedule.now') }}</AppButton>
          <AppButton variant="danger" :aria-label="`${t('action.delete')}: ${nameOf(one.view)}`" @click="ask(one)">{{ t('action.delete') }}</AppButton>
        </div>
      </li>
    </ul>
    <section v-if="live.reminders.length" class="mt-8" @focusin="within = true">
      <h2 class="mb-3 text-lg">{{ t('reminder.title') }}</h2>
      <ul class="grid gap-4">
        <li v-for="one in live.reminders" :key="one.id" class="grid gap-2 rounded border border-hair p-4">
          <p class="text-muted">{{ formatSoon(one.at) }}</p>
          <MessageContent :id="`reminder-${one.id}`" :me="live.me" :html="one.html" />
          <div><AppButton variant="danger" :aria-label="`${t('action.delete')}: ${formatSoon(one.at)}`" :aria-describedby="`reminder-${one.id}`" @click="askReminder(one)">{{ t('action.delete') }}</AppButton></div>
        </li>
      </ul>
    </section>
    <ScheduleDialog v-if="before" v-model:open="changing" :before="before" :save="save" />
    <AppDialog :open="!!doomed" :title="t('schedule.delete')" @update:open="doomed = undefined">
      <p v-if="doomed"><bdi>{{ nameOf(doomed.view) }}</bdi></p>
      <p v-if="problem" role="alert" class="mt-3 font-bold text-accent">{{ problem }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :disabled="busy" @click="doomed && remove(doomed)">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
    <AppDialog :open="!!doomedReminder" :title="t('reminder.delete')" @update:open="doomedReminder = undefined">
      <template v-if="doomedReminder">
        <p class="mb-2 text-muted">{{ formatSoon(doomedReminder.at) }}</p>
        <MessageContent :me="live.me" :html="doomedReminder.html" />
      </template>
      <p v-if="problem" role="alert" class="mt-3 font-bold text-accent">{{ problem }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :disabled="busy" @click="doomedReminder && forget(doomedReminder)">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
