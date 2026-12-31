<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'

// Makes a poll, adds an option to one, or changes its question. `save` says what went wrong.
const props = defineProps<{ kind: 'new' | 'option' | 'question'; question?: string; taken?: readonly string[]; most?: number; save: (text: string, options: string) => Promise<string | undefined> | string | undefined }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const form = useId()
const text = ref('')
const options = ref('')
const busy = ref(false)
const problem = ref<string>()
watch(open, () => {
  text.value = props.kind === 'question' ? props.question ?? '' : ''
  options.value = ''
  problem.value = undefined
}, { immediate: true })
watch([text, options], () => (problem.value = undefined))
const dirty = computed(() => !!options.value || text.value !== (props.kind === 'question' ? props.question ?? '' : ''))
const title = computed(() => t(({ new: 'poll.new', option: 'poll.addOption', question: 'poll.changeQuestion' } as const)[props.kind]))
async function submit() {
  const wanted = text.value.trim()
  if (busy.value) return
  if (!wanted) return void (problem.value = t(props.kind === 'option' ? 'poll.optionMissing' : 'poll.questionMissing'))
  if (props.taken?.includes(wanted)) return void (problem.value = t('poll.taken'))
  if (props.kind !== 'new' && [...wanted].length > 1000) return void (problem.value = t('compose.tooLong', { n: [...wanted].length - 1000 }))
  busy.value = true
  problem.value = await props.save(wanted, options.value)
  busy.value = false
  if (!problem.value) open.value = false
}
</script>

<template>
  <AppDialog v-model:open="open" :title="title" :dirty="dirty">
    <form :id="form" class="grid" @submit.prevent="submit">
      <FormField :label="t(kind === 'option' ? 'poll.option' : 'poll.question')" :error="problem"><TextInput v-model="text" /></FormField>
      <FormField v-if="kind === 'new'" :label="t('poll.options')" :hint="t('poll.optionsHint')"><TextArea v-model="options" /></FormField>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" type="submit" :form="form" :busy="busy">{{ t(kind === 'new' ? 'compose.send' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
