<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { zulip } from '../api/zulip'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { roles } from '../people/roles'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import SelectInput from '../ui/SelectInput.vue'
import { daysName, daysWith, deletesMore } from './limits'

// For how long messages are kept, in a channel or in the organization. The value is as in
// Zulip's API: -1 is forever, and null what the organization has.
const props = defineProps<{ channel?: number; value: number | null }>()
const { t, locale } = useI18n()
const { formatTime } = useDates()
const live = useLiveStore()
const owner = computed(() => live.role === roles.owner)
const all = computed(() => Number(live.realm.message_retention_days ?? -1))
const inWords = (days: number) => days < 0 ? t('retention.forever') : daysName(days, locale.value)
const options = computed(() => [
  ...(props.channel ? [{ value: 'realm_default', label: t('retention.same', { time: inWords(all.value) }) }] : []),
  { value: 'unlimited', label: t('retention.forever') },
  ...daysWith(props.value).map(days => ({ value: String(days), label: daysName(days, locale.value) })),
])
const saved = computed(() => props.value === null ? 'realm_default' : props.value < 0 ? 'unlimited' : String(props.value))
const chosen = ref(saved.value)
const starts = ref<string | null>()
/** What the owner is asked about: this choice, and how many messages it would delete now. */
const question = ref<{ value: string; count: number }>()
const busy = ref(false)
const failed = ref(false)
let asked = 0
let latest = 0
const daysOf = (value: string) => value === 'realm_default' ? all.value : value === 'unlimited' ? -1 : Number(value)

async function ask(days?: number) {
  const { data } = await api.GET('/whisperwell/1/retention', { params: { query: { channel: props.channel, days } } })
  if (!data) throw new Error()
  return data
}
watch([saved, all, owner, () => props.channel], async () => {
  chosen.value = saved.value
  question.value = undefined
  latest++
  starts.value = null
  const now = ++asked
  const answer = owner.value ? await ask().then(a => a.startsAt, () => null) : null
  if (now === asked) starts.value = answer
}, { immediate: true })

async function choose(value: string) {
  chosen.value = value
  failed.value = false
  const mine = ++latest
  if (!deletesMore(daysOf(value), daysOf(saved.value))) return save(value)
  try {
    const { messages } = await ask(daysOf(value))
    // Another choice can have been made since.
    if (mine === latest) question.value = { value, count: messages }
  } catch {
    if (mine === latest) stop(true)
  }
}
function stop(error = false) {
  question.value = undefined
  failed.value = error
  chosen.value = saved.value
}
async function save(choice: string) {
  const value = /^\d/.test(choice) ? Number(choice) : choice
  busy.value = true
  try {
    const values = { message_retention_days: value } as object
    if (props.channel) await zulip('patch', '/streams/{stream_id}', { path: { stream_id: props.channel }, values })
    else await zulip('patch', '/realm', { values })
    question.value = undefined
  } catch {
    stop(true)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <FormField v-if="owner" :label="t('retention.label')" :hint="channel ? undefined : t('retention.hint')">
      <SelectInput :model-value="chosen" :options="options" @update:model-value="choose" />
    </FormField>
    <template v-else>
      <p class="font-bold">{{ t('retention.label') }}</p>
      <p>{{ inWords(daysOf(saved)) }}</p>
      <p v-if="!channel" class="text-muted">{{ t('permissions.owners') }}</p>
    </template>
    <p v-if="starts" class="mt-1">{{ t('retention.starts', { date: formatTime(starts) }) }}</p>
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
    <AppDialog v-if="question" :open="true" :title="t('retention.title')" @update:open="stop()">
      <p>{{ t('retention.count', { time: inWords(daysOf(question.value)), count: question.count.toLocaleString(locale) }) }}</p>
      <p class="mt-3">{{ t('retention.warning') }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :busy="busy" :disabled="busy" @click="save(question.value)">{{ t('action.save') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
