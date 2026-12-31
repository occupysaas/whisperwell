<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import IconButton from '../ui/IconButton.vue'
import TextInput from '../ui/TextInput.vue'

// Words that someone wants to hear about. The list itself comes with a live event.
const { t } = useI18n()
const live = useLiveStore()
const text = ref('')
const problem = ref('')
const busy = ref(false)
const most = 100
const words = computed(() => [...live.alertWords].sort((a, b) => a.localeCompare(b)))

async function change(method: 'post' | 'delete', word: string) {
  if (busy.value) return false
  busy.value = true
  problem.value = ''
  const saved = await live.changeAlertWords(method, word)
  busy.value = false
  if (!saved) problem.value = 'error.save'
  return saved
}
async function add() {
  const word = text.value.trim()
  if (!word) return
  if (live.alertWords.length >= most) problem.value = 'alerts.full'
  else if (await change('post', word)) text.value = ''
}
async function remove(word: string) {
  // The button goes away, so the field takes the focus.
  if (await change('delete', word)) await nextTick(() => document.querySelector<HTMLElement>('#alert-words input')?.focus())
}
</script>

<template>
  <section id="alert-words" aria-labelledby="alert-words-title">
    <h3 id="alert-words-title" class="text-lg font-bold">{{ t('alerts.title') }}</h3>
    <p class="mb-3">{{ t('alerts.text') }}</p>
    <form @submit.prevent="add">
      <FormRow>
        <FormField :label="t('alerts.word')" :error="problem && t(problem, { most })"><TextInput v-model="text" :maxlength="100" autocomplete="off" /></FormField>
        <FormActions><AppButton type="submit">{{ t('alerts.add') }}</AppButton></FormActions>
      </FormRow>
    </form>
    <ul v-if="words.length" :aria-label="t('alerts.title')" class="flex flex-wrap gap-2">
      <li v-for="word in words" :key="word" class="flex min-w-0 items-center rounded bg-tag ps-3">
        <bdi class="min-w-0 wrap-anywhere">{{ word }}</bdi>
        <IconButton icon="close" :label="t('compose.dismiss', { name: word })" @click="remove(word)" />
      </li>
    </ul>
  </section>
</template>
