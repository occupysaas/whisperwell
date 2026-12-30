<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import AppButton from '../ui/AppButton.vue'

/** Sends a password link, an invitation to an account while passwords are off,
 * or a test message if there is neither. */
const { address, token, account } = defineProps<{ address: string; token?: string; account?: number }>()
const { t } = useI18n()
const busy = ref(false)
const sent = ref(false)
const failed = ref(false)
/** What the mail server said, or why Whisperwell didn't ask it. */
const reason = ref('')

function post() {
  if (token) return api.POST('/whisperwell/1/email/password-link', { body: { token } })
  if (account) return api.POST('/whisperwell/1/people/{userId}/invitation', { params: { path: { userId: account } } })
  return api.POST('/whisperwell/1/email/test')
}

async function send() {
  if (busy.value) return
  busy.value = true
  sent.value = failed.value = false
  reason.value = ''
  try {
    const { response, error } = await post()
    sent.value = response.ok
    failed.value = !response.ok
    reason.value = (error as { errorMessages?: string[] } | undefined)?.errorMessages?.[0] ?? ''
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="wrap-anywhere">
    <AppButton :busy="busy" @click="send">{{ t(token || account ? 'email.send' : 'email.test') }}</AppButton>
    <p role="status"><I18nT v-if="sent" keypath="email.sent" tag="span" class="mt-2 block" scope="global"><template #address><bdi>{{ address }}</bdi></template></I18nT></p>
    <div role="alert"><template v-if="failed">
      <p class="mt-2 font-bold text-accent">{{ t(reason ? 'email.failed' : 'error.save') }}</p>
      <p v-if="reason" lang="en" dir="ltr" class="text-start">{{ reason }}</p>
    </template></div>
  </div>
</template>
