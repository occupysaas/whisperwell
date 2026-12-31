<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppButton from '../ui/AppButton.vue'
import PageHeader from '../ui/PageHeader.vue'

// The link in emails about missed messages. Opening it changes nothing, because
// programs that check links in emails open them too.
const { t } = useI18n()
const route = useRoute()
const state = ref<'ask' | 'busy' | 'done'>('ask')
const problem = ref('')

async function stop() {
  if (state.value === 'busy') return
  state.value = 'busy'
  problem.value = ''
  try {
    // Mail programs send the same request, so it isn't in the API's description.
    const answer = await fetch(`/email/stop/${encodeURIComponent(String(route.params.token))}`, { method: 'POST', body: new URLSearchParams({ 'List-Unsubscribe': 'One-Click' }) })
    if (answer.ok) state.value = 'done'
    else problem.value = answer.status === 404 ? 'email.stopWrong' : 'error.connection'
  } catch {
    problem.value = 'error.connection'
  }
  if (problem.value) state.value = 'ask'
}
</script>

<template>
  <div class="mx-auto max-w-sm">
    <PageHeader :title="t('email.stop')" />
    <p v-if="state !== 'done'" class="mb-4">{{ t('email.stopText') }}</p>
    <div role="alert"><p v-if="problem" class="mb-4 font-bold text-accent">{{ t(problem) }}</p></div>
    <AppButton v-if="state !== 'done'" variant="primary" class="w-full" @click="stop">{{ t('email.stop') }}</AppButton>
    <div role="status"><p v-if="state === 'done'">{{ t('email.stopped') }}</p></div>
  </div>
</template>
