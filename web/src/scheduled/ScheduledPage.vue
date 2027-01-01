<script setup lang="ts">
import { nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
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
import { placeOf } from '../writing/drafts'
import { useWritingStore } from '../writing/writing'
import type { Scheduled } from './scheduled'
import ScheduleDialog from './ScheduleDialog.vue'

// What someone wants to send later.
const { t } = useI18n()
const live = useLiveStore()
const writing = useWritingStore()
const router = useRouter()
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

async function use(one: Scheduled, action: () => Promise<void>) {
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
// The server first checks that it can be sent, so that a refused one stays here. Then it
// leaves the list, so that it can't go out twice.
const sendNow = (one: Scheduled) => use(one, async () => {
  await zulip('patch', '/scheduled_messages/{scheduled_message_id}', { ...path(one.id), values: { content: one.text } })
  await zulip('delete', '/scheduled_messages/{scheduled_message_id}', path(one.id))
  writing.send(one.view, placeOf(one.view, live.me), one.text, true)
  await router.push(address(one.view))
})

const doomed = ref<Scheduled>()
const remove = (one: Scheduled) => use(one, async () => {
  await zulip('delete', '/scheduled_messages/{scheduled_message_id}', path(one.id))
  removed = one.id
  doomed.value = undefined
})
// The button that had the focus goes with its message, before or after the dialog closes.
let removed: number | undefined
watch([doomed, () => live.scheduled], async () => {
  if (removed === undefined || doomed.value || live.scheduled.some((m) => m.id === removed)) return
  removed = undefined
  await nextTick()
  await nextTick() // the dialog closes one later
  root.value?.querySelector('h1')?.focus()
})
function ask(one: Scheduled) {
  problem.value = undefined
  doomed.value = one
}
</script>

<template>
  <div ref="root" class="mx-auto max-w-3xl">
    <PageHeader :title="t('schedule.title')" />
    <LoadingSpinner v-if="!live.ready" />
    <EmptyState v-else-if="!live.scheduled.length" quiet :title="t('schedule.empty')" :text="t('schedule.how')" />
    <ul v-else class="grid gap-4">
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
          <AppButton v-if="!one.failed" :disabled="busy" :aria-label="`${t('schedule.now')}: ${nameOf(one.view)}`" @click="sendNow(one)">{{ t('schedule.now') }}</AppButton>
          <AppButton variant="danger" :aria-label="`${t('action.delete')}: ${nameOf(one.view)}`" @click="ask(one)">{{ t('action.delete') }}</AppButton>
        </div>
      </li>
    </ul>
    <ScheduleDialog v-if="before" v-model:open="changing" :before="before" :save="save" />
    <AppDialog :open="!!doomed" :title="t('schedule.delete')" @update:open="doomed = undefined">
      <p v-if="doomed"><bdi>{{ nameOf(doomed.view) }}</bdi></p>
      <p v-if="problem" role="alert" class="mt-3 font-bold text-accent">{{ problem }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :disabled="busy" @click="doomed && remove(doomed)">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
