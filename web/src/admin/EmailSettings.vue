<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import SendEmail from '../people/SendEmail.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'

const { t } = useI18n()
const session = useSessionStore()
const settings = ref<Schemas['EmailSettings']>()
const failed = ref(false)
/** How Whisperwell signs in to the mail server, as a message key. */
const signInLabel = computed(() => ({
  none: 'email.signInNone', password: 'email.signInPassword', oauth: 'email.signInOauth',
})[settings.value?.signIn ?? 'none'])

async function load() {
  failed.value = false
  try {
    settings.value = (await api.GET('/whisperwell/1/email')).data
    failed.value = !settings.value
  } catch {
    failed.value = true
  }
}
onMounted(load)
</script>

<template>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!settings" />
  <EmptyState v-else-if="!settings.server" :title="t('email.off')" :text="t('email.offText')" />
  <div v-else class="grid max-w-xl gap-4 wrap-anywhere">
    <dl class="grid gap-3">
      <div><dt class="font-bold">{{ t('email.server') }}</dt><dd><bdi>{{ settings.server }}</bdi></dd></div>
      <div><dt class="font-bold">{{ t('email.from') }}</dt><dd><bdi>{{ settings.from }}</bdi></dd></div>
      <div><dt class="font-bold">{{ t('email.signIn') }}</dt><dd>{{ t(signInLabel) }}</dd></div>
    </dl>
    <p class="text-muted">{{ t('email.fixed') }}</p>
    <SendEmail :address="session.user?.emailAddress ?? ''" />
  </div>
</template>
