<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import FormField from '../ui/FormField.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'

// Asks for a link to set a new password. The page never learns whether the address
// has an account, and says so.
const { t, locale } = useI18n()
const email = ref('')
const invalid = ref('')
const problem = ref('')
const sent = ref('')
const busy = ref(false)

async function send() {
  if (busy.value) return
  problem.value = sent.value = ''
  const address = email.value.trim()
  invalid.value = address ? '' : 'signIn.emailMissing'
  if (invalid.value) return focusError('#forgotten')
  busy.value = true
  try {
    const { response } = await api.POST('/whisperwell/1/password/forgotten', { body: { email: address, language: locale.value } })
    if (response.ok) sent.value = address
    else if (response.status === 400) {
      invalid.value = 'forgotten.wrong'
      void focusError('#forgotten')
    } else problem.value = response.status === 429 ? 'signIn.limited' : response.status === 403 || response.status === 409 ? 'forgotten.off' : 'error.connection'
  } catch {
    problem.value = 'error.connection'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="mx-auto max-w-sm">
    <PageHeader :title="t('signIn.forgotten')" />
    <p class="mb-4">{{ t('forgotten.text') }}</p>
    <form id="forgotten" novalidate @submit.prevent="send">
      <FormField :label="t('signIn.email')" :error="invalid && t(invalid)"><TextInput v-model="email" type="email" autocomplete="username" /></FormField>
      <div role="alert">
        <p v-if="problem" class="mb-4 font-bold text-accent">{{ t(problem) }}</p>
      </div>
      <AppButton type="submit" variant="primary" class="w-full">{{ t('forgotten.send') }}</AppButton>
    </form>
    <div role="status" class="wrap-anywhere">
      <i18n-t v-if="sent" keypath="forgotten.sent" tag="p" class="mt-4"><template #address><bdi class="font-bold">{{ sent }}</bdi></template></i18n-t>
    </div>
    <RouterLink to="/sign-in" class="mt-3 inline-flex min-h-11 items-center font-bold text-accent underline">{{ t('forgotten.back') }}</RouterLink>
  </div>
</template>
