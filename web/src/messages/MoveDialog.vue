<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import { byName } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import ComboInput from '../ui/ComboInput.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { moveRights } from './allowed'
import type { Message } from './message'

const props = defineProps<{ message: Message; whole: boolean; now: number }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const live = useLiveStore()
const { topicName, topicMeant } = useNames()
const channel = ref(String(props.message.stream_id))
const topic = ref(props.message.subject)
const mode = ref(props.whole ? 'change_all' : 'change_one')
const leave = ref(false)
const announce = ref(true)
const saving = ref(false)
const problem = ref('')
const rights = computed(() => moveRights(live, props.message, props.now, Number(channel.value)))
const channels = computed(() => [...live.channels.values()].filter((c) => c.subscribed && !c.archived).sort(byName).map((c) => ({ value: String(c.id), label: c.name })))
watch(channel, (id) => live.loadTopics(Number(id)).catch(() => {}), { immediate: true })
const topics = computed(() => [...live.topics.get(Number(channel.value))?.values() ?? []].sort((a, b) => b.last - a.last).map((one) => topicName(one.name)))
const choices = computed(() => [
  { value: 'change_one', label: t('move.one') },
  { value: 'change_later', label: t('move.later') },
  { value: 'change_all', label: t('move.all') },
])
const destination = computed(() => rights.value.out ? Number(channel.value) : props.message.stream_id)
const name = computed(() => rights.value.rename ? topicMeant(topic.value) : props.message.subject)
const changed = computed(() => destination.value !== props.message.stream_id || name.value !== props.message.subject)

async function save() {
  if (!changed.value || saving.value) return
  saving.value = true
  problem.value = ''
  try {
    await zulip('patch', '/messages/{message_id}', { path: { message_id: props.message.id }, values: {
      stream_id: destination.value !== props.message.stream_id ? destination.value : undefined,
      topic: name.value !== props.message.subject ? name.value : undefined,
      propagate_mode: mode.value as 'change_one' | 'change_later' | 'change_all',
      send_notification_to_new_thread: announce.value, send_notification_to_old_thread: leave.value,
    } })
    emit('close')
  } catch (error) {
    if (!(error instanceof ZulipError) || error.status >= 500 || error.status === 429) problem.value = t('error.connection')
    else if (error.code === 'MOVE_MESSAGES_TIME_LIMIT_EXCEEDED') problem.value = t('move.recent', { count: error.data.total_messages_allowed_to_move })
    else problem.value = t(error.message.includes('time limit') ? 'move.late' : 'move.denied')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog :open="true" :title="t(whole ? 'move.topic' : 'move.message')" @update:open="emit('close')">
    <form id="move-message" class="grid gap-4" @submit.prevent="save">
      <FormField v-if="rights.out" :label="t('switch.channel')"><SearchInput v-model="channel" :options="channels" /></FormField>
      <FormField v-if="rights.rename" :label="t('compose.topic')"><ComboInput v-model="topic" :options="topics" :most="60" /></FormField>
      <FormField v-if="!whole" :label="t('move.which')"><SelectInput v-model="mode" :options="choices" /></FormField>
      <CheckBox v-model="announce" :label="t('move.newNote')" />
      <CheckBox v-model="leave" :label="t('move.oldNote')" />
      <p v-if="problem" role="alert" class="font-bold text-accent">{{ problem }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" type="submit" form="move-message" :busy="saving" :disabled="saving || !changed">{{ t('move.action') }}</AppButton>
    </template>
  </AppDialog>
</template>
