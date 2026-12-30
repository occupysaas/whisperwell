<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import { focusError } from '../app/focus'
import { afterSignIn } from '../router'
import { rememberOidcReturn, takeOidcReturn, useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import FormField from '../ui/FormField.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const email = ref('')
const password = ref('')
const tried = ref(false)
const busy = ref(false)
const problem = ref<'wrong' | 'limited' | 'failed'>()
const emailError = computed(() => (tried.value && !email.value.trim() ? t('signIn.emailMissing') : ''))
const passwordError = computed(() => (tried.value && !password.value ? t('signIn.passwordMissing') : ''))

const providers = ref<{ id: string; name: string }[]>([])
// Unknown until the server has said how people may sign in.
const passwords = ref<boolean>()
const forgotten = ref(false)
const destination = computed(() => afterSignIn(route.query.to))
const messages = new Map([
  ['oidc-unavailable', 'oidc.unavailable'],
  ['oidc-refused', 'oidc.refused'],
  ['oidc-desktop', 'oidc.desktop'],
  ['oidc-expired', 'oidc.expired'],
  ['oidc-unverified', 'oidc.unverified'],
  ['oidc-no-account', 'oidc.noAccount'],
  ['oidc-inactive', 'oidc.inactive'],
  ['oidc-use-link', 'oidc.useLink'],
  ['oidc-other-address', 'oidc.otherAddress'],
])
const failure = ref('')
const signedOut = ref(false)
const failureText = computed(() => passwords.value === false && ['oidc.failed', 'oidc.refused', 'oidc.unavailable'].includes(failure.value) ? 'oidc.failedOnly' : failure.value)

onMounted(async () => {
  const saved = takeOidcReturn()
  const { error, 'signed-out': back, ...query } = route.query
  signedOut.value = back !== undefined
  if (error !== undefined) {
    failure.value = (typeof error === 'string' && messages.get(error)) || 'oidc.failed'
    if (query.to === undefined && saved && saved !== '/') query.to = afterSignIn(saved)
  }
  if (error !== undefined || signedOut.value) void router.replace({ query, hash: route.hash })
  try {
    const { data } = await api.GET('/whisperwell/1/oidc')
    providers.value = data?.providers ?? []
    passwords.value = data?.passwords ?? true
    forgotten.value = data?.forgotten ?? false
  } catch {
    passwords.value = true // it works without the providers
  }
})

async function submit() {
  failure.value = ''
  tried.value = true
  if (emailError.value || passwordError.value) return focusError('#sign-in')
  if (busy.value) return
  busy.value = true
  problem.value = undefined
  const result = await session.signIn(email.value, password.value)
  if (result === 'done') await router.replace(destination.value)
  else problem.value = result
  busy.value = false
}
</script>

<template>
  <div class="mx-auto max-w-sm">
    <PageHeader :title="t('signIn.title')" />
    <!-- The page checks the fields itself, so messages are in the chosen language. -->
    <div role="alert">
      <p v-if="failure && passwords !== undefined" class="mb-4 font-bold text-accent">{{ t(failureText) }}</p>
    </div>
    <p role="status" :class="{ 'mb-4': signedOut }">{{ signedOut ? t('oidc.signedOut') : '' }}</p>
    <p v-if="passwords === false && !providers.length" class="mb-4">{{ t('signIn.nobody') }}</p>
    <form v-if="passwords" id="sign-in" novalidate @submit.prevent="submit">
      <FormField :label="t('signIn.email')" :error="emailError"><TextInput v-model="email" type="email" autocomplete="username" /></FormField>
      <FormField :label="t('signIn.password')" :error="passwordError"><TextInput v-model="password" type="password" autocomplete="current-password" /></FormField>
      <div role="alert">
        <p v-if="problem" class="mb-4 font-bold text-accent">{{ t(problem === 'failed' ? 'error.connection' : `signIn.${problem}`) }}</p>
      </div>
      <AppButton type="submit" variant="primary" class="w-full">{{ t('signIn.submit') }}</AppButton>
      <RouterLink v-if="forgotten" to="/forgotten-password" class="mt-1 inline-flex min-h-11 items-center font-bold text-accent underline">{{ t('signIn.forgotten') }}</RouterLink>
    </form>
    <AppButton v-for="p in providers" :key="p.id" class="mt-3 w-full text-center wrap-anywhere" :href="`/whisperwell/1/oidc/start/${p.id}?return=${encodeURIComponent(destination)}`" @click="rememberOidcReturn(destination)">
      <i18n-t keypath="oidc.signIn" tag="span" class="min-w-0"><template #name><bdi>{{ p.name }}</bdi></template></i18n-t>
    </AppButton>
  </div>
</template>
