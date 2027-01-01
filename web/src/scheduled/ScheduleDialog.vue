<script setup lang="ts">
import { computed, nextTick, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { fieldsOf, secondsOf, usualTimes } from './scheduled'

// Chooses a time for a message. With `before`, it also changes the text, and with
// `reminder` it's about a reminder, whose text is a note. `save` says what went wrong.
const props = defineProps<{ before?: { at: number; text: string }; reminder?: boolean; save: (at: number, text: string) => Promise<string | undefined> }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const live = useLiveStore()
const form = useId()
const fields = useTemplateRef('fields')
const date = ref('')
const time = ref('')
const text = ref('')
const start = ref('')
const busy = ref(false)
const past = ref(false)
const problem = ref<string>()
const now = () => [date.value, time.value, text.value].join('\n')
/** Counts the times it opened. An answer for an earlier one means nothing for this one. */
let opening = 0
watch(open, () => {
  opening++
  busy.value = false
  // A time that is over needs another one.
  const at = props.before && props.before.at > Date.now() / 1000 ? props.before.at : usualTimes().find((at) => at > Date.now() / 1000 + 12 * 3600) ?? usualTimes().at(-1)!
  ;({ date: date.value, time: time.value } = fieldsOf(at))
  text.value = props.before?.text ?? ''
  start.value = now()
  past.value = false
  problem.value = undefined
}, { immediate: true })
watch([date, time, text], () => {
  past.value = false
  problem.value = undefined
})
/** As the server counts. It keeps the spaces at the start of a note. */
const over = computed(() => (props.reminder ? [...text.value.trimEnd()].length - 1000 : [...text.value.trim()].length - live.limits.text))
const name = computed(() => t(props.reminder ? 'reminder.action' : props.before ? 'message.editing' : 'schedule.menu'))
async function submit() {
  if (busy.value || over.value > 0 || (props.before && !text.value.trim())) return
  const old = fieldsOf(props.before?.at ?? 0)
  // The fields have no seconds. An untouched time stays exactly as it was.
  const at = props.before && old.date === date.value && old.time === time.value ? props.before.at : secondsOf(date.value, time.value)
  if (at === undefined || at <= Date.now() / 1000) return void (past.value = true)
  busy.value = true
  const mine = opening
  const wrong = await props.save(at, text.value)
  if (mine !== opening) return
  busy.value = false
  problem.value = wrong
  if (!wrong) return void (open.value = false)
  // The fields were off, and lost the focus.
  await nextTick()
  if (!document.activeElement?.closest('dialog')?.contains(fields.value)) fields.value?.querySelector('input')?.focus()
}
</script>

<template>
  <AppDialog v-model:open="open" :title="name" :dirty="now() !== start">
    <form :id="form" @submit.prevent="submit">
      <!-- What someone changed while the server works would be lost. -->
      <fieldset ref="fields" :disabled="busy" class="min-w-0">
      <FormField v-if="before" :label="t('schedule.text')" :error="over > 0 ? t('compose.tooLong', { n: over }) : undefined"><TextArea v-model="text" /></FormField>
      <FormRow>
        <FormField :label="t('fields.date')" :error="past ? t('schedule.past') : undefined"><TextInput v-model="date" type="date" /></FormField>
        <FormField :label="t('schedule.time')"><TextInput v-model="time" type="time" /></FormField>
      </FormRow>
      <FormField v-if="reminder" :label="t('reminder.note')" :hint="t('reminder.noteHint')" :error="over > 0 ? t('compose.tooLong', { n: over }) : undefined"><TextInput v-model="text" /></FormField>
      </fieldset>
      <p v-if="problem" role="alert" class="font-bold wrap-anywhere text-accent">{{ problem }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" type="submit" :form="form" :busy="busy" :disabled="!!before && !text.trim()">{{ t(reminder ? 'reminder.save' : before ? 'action.save' : 'schedule.menu') }}</AppButton>
    </template>
  </AppDialog>
</template>
