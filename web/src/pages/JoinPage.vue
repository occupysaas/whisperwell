<script setup lang="ts">
import { computed, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, type Schemas } from '../api/client'
import { focusError } from '../app/focus'
import { useUnsaved } from '../app/unsaved'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'

// Accepts an invitation. Its secret is in the address after the #, which browsers
// don't send. With a link for several people, someone signs in through a provider, or
// first confirms their address: the email leads here again, with a secret of its own.
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const status = ref<'loading' | 'ready' | 'ended' | 'off' | 'limited' | 'failed'>('loading')
const invitation = ref<Schemas['JoinInvitation']>()
const providers = ref<{ id: string; name: string }[]>([])
const token = computed(() => route.hash.slice(1))
const email = ref('')
const name = ref('')
const password = ref('')
const errors = ref<{ email?: string; name?: string; password?: string }>({})
const problem = ref('')
const taken = ref(false)
const sent = ref('')
const busy = ref('')
const dirty = ref(false)
watchEffect(() => (dirty.value = !!password.value))
useUnsaved(() => dirty.value)
let latest = 0

const states: Record<number, typeof status.value> = { 400: 'ended', 403: 'off', 409: 'off', 429: 'limited' }

async function load() {
  const mine = ++latest
  status.value = 'loading'
  sent.value = problem.value = password.value = email.value = busy.value = ''
  taken.value = false
  errors.value = {}
  try {
    const [{ data, response }, about] = await Promise.all([api.POST('/whisperwell/1/join/look', { body: { token: token.value } }), api.GET('/whisperwell/1/oidc')])
    if (mine !== latest) return
    invitation.value = data
    providers.value = about.data?.providers ?? []
    name.value = data?.name ?? ''
    // Without the list of providers, the page can't say how to get in.
    status.value = !data ? states[response.status] ?? 'failed' : about.data ? 'ready' : 'failed'
  } catch {
    if (mine === latest) status.value = 'failed'
  }
}
watch(token, load, { immediate: true })

/** Shows the page of a refusal that nothing on this page can change. */
function refuse(code: number) {
  if (code === 429) problem.value = 'signIn.limited'
  else if (states[code]) status.value = states[code]
  else problem.value = 'error.connection'
}

/** Someone may open another invitation before an answer arrives. It is about the
 * old one then, and `old` says so. */
async function run(what: string, ask: (old: () => boolean) => Promise<void>) {
  if (busy.value) return
  const mine = latest
  const old = () => mine !== latest
  busy.value = what
  problem.value = ''
  taken.value = false
  try {
    await ask(old)
  } catch {
    if (!old()) problem.value = 'error.connection'
  } finally {
    if (!old()) busy.value = ''
  }
}

const confirmAddress = () => run('address', async (old) => {
  const address = email.value.trim()
  sent.value = ''
  errors.value = address ? {} : { email: 'signIn.emailMissing' }
  if (!address) return void focusError('#join')
  const { response, error } = await api.POST('/whisperwell/1/join/address', { body: { token: token.value, email: address, language: locale.value } })
  if (old()) return
  if (response.ok) sent.value = address
  else if (response.status === 400 && 'email' in (error?.errors ?? {})) {
    errors.value = { email: 'forgotten.wrong' }
    void focusError('#join')
  } else refuse(response.status)
})

const create = () => run('create', async (old) => {
  const length = [...password.value].length
  errors.value = { ...(name.value.trim() ? {} : { name: 'people.nameError' }), ...(length < 12 || length > 128 ? { password: 'password.length' } : {}) }
  if (Object.keys(errors.value).length) return void focusError('#join')
  const { response, error } = await api.POST('/whisperwell/1/join', { body: { token: token.value, name: name.value, password: password.value } })
  // They have their account and its session, whatever is open now.
  if (response.ok) {
    dirty.value = false
    password.value = ''
    await session.load()
    await router.replace('/')
  } else if (old()) return
  else if (response.status === 400 && 'email' in (error?.errors ?? {})) taken.value = true
  else if (response.status === 400 && 'name' in (error?.errors ?? {})) {
    errors.value = { name: 'people.nameWrong' }
    void focusError('#join')
  } else refuse(response.status)
})

const through = (id: string) => run(id, async (old) => {
  const { data, response } = await api.POST('/whisperwell/1/join/provider', { body: { token: token.value, provider: id } })
  if (old()) return
  if (data) {
    dirty.value = false
    password.value = ''
    location.assign(data.url)
  } else if (response.status === 503) problem.value = 'oidc.unavailable'
  else refuse(response.status)
})
</script>

<template>
  <div class="mx-auto max-w-sm">
    <PageHeader :title="t('join.title')" />
    <LoadingSpinner v-if="status === 'loading'" />
    <EmptyState v-else-if="status === 'failed'" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <template v-else-if="status !== 'ready' || !invitation">
      <p role="alert" class="font-bold">{{ t(status === 'off' ? 'join.off' : status === 'limited' ? 'signIn.limited' : 'join.ended') }}</p>
      <RouterLink to="/sign-in" class="mt-3 inline-flex min-h-11 items-center font-bold text-accent underline">{{ t('forgotten.back') }}</RouterLink>
    </template>
    <div v-else class="wrap-anywhere">
      <i18n-t keypath="join.invitedBy" tag="p" class="mb-4"><template #name><bdi class="font-bold">{{ invitation.inviter }}</bdi></template></i18n-t>
      <i18n-t v-if="session.status === 'signedIn'" keypath="join.signedIn" tag="p" class="mb-4"><template #name><bdi class="font-bold">{{ session.user?.displayName }}</bdi></template></i18n-t>

      <template v-if="providers.length">
        <i18n-t v-if="invitation.email" keypath="join.provider" tag="p"><template #address><bdi class="font-bold">{{ invitation.email }}</bdi></template></i18n-t>
        <p v-else>{{ t('join.through') }}</p>
        <AppButton v-for="p in providers" :key="p.id" class="mt-3 w-full text-center" :busy="busy === p.id" @click="through(p.id)">
          <i18n-t keypath="oidc.signIn" tag="span" class="min-w-0"><template #name><bdi>{{ p.name }}</bdi></template></i18n-t>
        </AppButton>
        <p v-if="invitation.passwords" class="mt-6 mb-4">{{ t('join.or') }}</p>
      </template>
      <p v-else-if="!invitation.passwords">{{ t('signIn.nobody') }}</p>

      <form v-if="invitation.passwords && !invitation.email" id="join" novalidate @submit.prevent="confirmAddress">
        <p class="mb-4">{{ t('join.address') }}</p>
        <FormField :label="t('signIn.email')" :error="errors.email && t(errors.email)"><TextInput v-model="email" type="email" autocomplete="email" /></FormField>
        <AppButton type="submit" variant="primary" class="w-full" :busy="busy === 'address'">{{ t('forgotten.send') }}</AppButton>
        <div role="status">
          <i18n-t v-if="sent" keypath="join.sent" tag="p" class="mt-4"><template #address><bdi class="font-bold">{{ sent }}</bdi></template></i18n-t>
        </div>
      </form>

      <form v-else-if="invitation.passwords" id="join" novalidate @submit.prevent="create">
        <FormField :label="t('signIn.email')"><TextInput :model-value="invitation.email" type="email" readonly autocomplete="username" /></FormField>
        <FormField :label="t('join.name')" :error="errors.name && t(errors.name)"><TextInput v-model="name" dir="auto" autocomplete="name" /></FormField>
        <FormField :label="t('signIn.password')" :hint="errors.password ? '' : t('password.length')" :error="errors.password && t(errors.password)"><TextInput v-model="password" type="password" autocomplete="new-password" /></FormField>
        <AppButton type="submit" variant="primary" class="w-full" :busy="busy === 'create'">{{ t('join.create') }}</AppButton>
      </form>
      <div role="alert">
        <p v-if="problem" class="mt-4 font-bold text-accent">{{ t(problem) }}</p>
        <p v-if="taken" class="mt-4 font-bold text-accent">{{ t('join.taken') }} <RouterLink to="/sign-in" class="underline">{{ t('signIn.submit') }}</RouterLink></p>
      </div>
    </div>
  </div>
</template>
