<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, type Schemas } from '../api/client'
import { zulip, ZulipError } from '../api/zulip'
import { catchFocus, focusError } from '../app/focus'
import { roleName, roles } from '../people/roles'
import SendEmail from '../people/SendEmail.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import AppPager from '../ui/AppPager.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'

type Person = Schemas['Person']
type Action = 'people.activate' | 'people.deactivate' | 'people.changeRole' | 'people.reset' | 'oidc.remove'

const { t } = useI18n()
const router = useRouter()
const session = useSessionStore()
const path = '/whisperwell/1/people'
const size = 25
const query = ref('')
const shown = ref('active')
const start = ref(0)
const found = ref<Schemas['PeoplePage']>()
const loading = ref(false)
const failed = ref(false)
let latest = 0

/** Whether people sign in with a password here. Without an answer the page
 * offers password links, which the server refuses while passwords are off. */
const passwords = ref(true)
async function readPasswords() {
  try {
    passwords.value = (await api.GET('/whisperwell/1/oidc')).data?.passwords ?? true
  } catch {
    // It stays as it is.
  }
}
const passwordsRead = readPasswords()

async function load() {
  const mine = ++latest
  failed.value = false
  loading.value = true
  try {
    const { data } = await api.GET(path, { params: { query: { query: query.value, active: shown.value === 'all' ? undefined : shown.value === 'active', startAt: start.value, maxResults: size } } })
    // A row only offers a password link while passwords are on, so it waits to know.
    await passwordsRead
    if (mine !== latest) return
    found.value = data
    failed.value = !data
  } catch {
    if (mine === latest) failed.value = true
  }
  if (mine === latest) loading.value = false
}
watch(start, load, { immediate: true })
watch([query, shown], (_, __, cleanup) => {
  const timer = setTimeout(() => {
    if (start.value) start.value = 0
    else void load()
  }, 200)
  cleanup(() => clearTimeout(timer))
})

const open = ref(false)
const role = ref(String(roles.member))
const link = ref('')
const address = computed(() => chosen.value?.user.emailAddress ?? '')
const busy = ref(false)
const error = ref('')
const chosen = ref<Person>()
const action = ref<Action>('people.changeRole')
const roleChanged = computed(() => !!chosen.value && Number(role.value) !== chosen.value.role)
const dirty = computed(() => action.value === 'people.changeRole' && roleChanged.value)

// Only owners change owners, and make others one.
const roleOptions = computed(() => Object.values(roles).filter((r) => session.owner || r !== roles.owner).map((r) => ({ value: String(r), label: t(roleName(r)) })))
const becomesOwner = computed(() => action.value === 'people.changeRole' && roleChanged.value && Number(role.value) === roles.owner)
const actions = (p: Person): Action[] => p.role === roles.owner && !session.owner ? [] : [
  p.user.active ? 'people.deactivate' : 'people.activate',
  'people.changeRole',
  ...(p.user.active && passwords.value ? ['people.reset' as const] : []),
  ...(p.providers.length && p.user.userId !== session.user?.userId ? ['oidc.remove' as const] : []),
]

function begin(key: Action, person: Person) {
  if (busy.value) return
  action.value = key
  chosen.value = person
  link.value = error.value = ''
  role.value = String(person.role)
  open.value = true
}

/** Changes someone in place, so the list stays and the button keeps the focus.
 * The list may have been read again while the dialog was open. */
function change(person: Person, now: Partial<Person>) {
  Object.assign(found.value?.values.find((p) => p.user.userId === person.user.userId) ?? person, now)
}

async function submit() {
  const person = chosen.value
  if (busy.value || !person) return
  const userId = person.user.userId
  const params = { path: { userId } }
  busy.value = true
  error.value = ''
  try {
    if (action.value === 'people.reset') {
      const { data, response } = await api.POST('/whisperwell/1/people/{userId}/link', { params })
      if (data) {
        if (!open.value) return
        link.value = location.origin + '/password#' + data.token
        await nextTick()
        document.querySelector<HTMLInputElement>('[data-password-link]')?.focus()
      } else {
        // The server also refuses if the person has just become an owner.
        if (response.status === 403) await readPasswords()
        error.value = response.status === 403 && !passwords.value ? 'signIn.passwordsOff' : response.status === 409 ? 'people.linkRefused' : 'error.save'
      }
    } else if (action.value === 'oidc.remove') {
      const { response } = await api.DELETE('/whisperwell/1/people/{userId}/oidc-link', { params })
      if (response.ok || response.status === 404) {
        change(person, { providers: [] })
        open.value = false
        void catchFocus(() => document.getElementById('person-' + userId))
      } else error.value = 'error.save'
    } else {
      const path = { user_id: userId }
      if (action.value === 'people.changeRole') await zulip('patch', '/users/{user_id}', { path, values: { role: Number(role.value) } })
      else if (action.value === 'people.deactivate') await zulip('delete', '/users/{user_id}', { path })
      else await zulip('post', '/users/{user_id}/reactivate', { path })
      open.value = false
      change(person, action.value === 'people.changeRole' ? { role: Number(role.value) } : { user: { ...person.user, active: action.value === 'people.activate' } })
      if (session.user?.userId === userId) {
        await session.load()
        if (!session.administrator) await router.replace('/')
      }
    }
  } catch (e) {
    error.value = person.role === roles.owner && e instanceof ZulipError && e.status === 400 ? 'people.lastOwner' : 'error.save'
  } finally {
    busy.value = false
  }
  if (error.value) void focusError('#person')
}
</script>

<template>
  <FormRow>
    <FormField :label="t('people.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
    <FormField :label="t('people.show')"><SelectInput v-model="shown" :options="[{ value: 'active', label: t('people.active') }, { value: 'inactive', label: t('people.inactive') }, { value: 'all', label: t('people.all') }]" /></FormField>
    <FormActions><AppButton variant="primary" @click="router.replace('/administration/invitations')">{{ t('invitations.invite') }}</AppButton></FormActions>
  </FormRow>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="loading || !found" />
  <EmptyState v-else-if="!found.values.length && !start" :title="t('people.empty')" />
  <ul v-else>
    <li v-for="p in found.values" :key="p.user.userId" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
      <div class="min-w-0 grow basis-64">
        <p class="font-bold"><bdi :id="`person-${p.user.userId}`" tabindex="-1">{{ p.user.displayName }}</bdi> · {{ t(roleName(p.role)) }}<template v-if="!p.user.active"> · {{ t('people.inactive') }}</template></p>
        <p class="text-muted"><bdi :id="`email-${p.user.userId}`">{{ p.user.emailAddress }}</bdi></p>
      </div>
      <AppButton v-for="(key, n) in actions(p)" :key="n" :aria-describedby="`person-${p.user.userId} email-${p.user.userId}`" @click="begin(key, p)">{{ t(key) }}</AppButton>
    </li>
  </ul>
  <AppPager v-if="found && !failed" v-model:start="start" :total="found.total" :size="size" />
  <AppDialog v-model:open="open" :title="link ? t('people.link') : t(action)" :dirty="dirty">
    <template v-if="link">
      <FormField :label="t('people.link')" :hint="t('people.linkHint')"><TextInput data-password-link :model-value="link" readonly dir="ltr" @focus="($event.target as HTMLInputElement).select()" /></FormField>
      <SendEmail v-if="session.email" class="mt-3" :address :token="link.split('#')[1]!" />
    </template>
    <form v-else id="person" novalidate @submit.prevent="submit">
      <p v-if="chosen" class="wrap-anywhere"><bdi>{{ chosen.user.displayName }}</bdi> · <bdi>{{ chosen.user.emailAddress }}</bdi></p>
      <FormField v-if="action === 'people.changeRole'" class="mt-3" :label="t('people.role')"><SelectInput v-model="role" :options="roleOptions" /></FormField>
      <div v-if="becomesOwner && chosen" class="mt-3 grid gap-3 wrap-anywhere">
        <p>{{ t('people.ownerWarning') }}</p>
        <p v-if="chosen.providers.length">{{ t('people.linkedTo') }} <bdi class="font-bold">{{ chosen.providers.join(', ') }}</bdi></p>
        <p v-else>{{ t('people.notLinked') }}</p>
      </div>
      <p v-if="action === 'oidc.remove'" class="mt-3">{{ t('oidc.adminWarning') }}</p>
      <p role="alert" class="text-accent">{{ error && t(error) }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton v-if="link" @click="open = false">{{ t('action.close') }}</AppButton>
      <template v-else>
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="person" variant="primary" :busy="busy">{{ t(action) }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
