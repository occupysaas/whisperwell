<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, type Schemas } from '../api/client'
import { zulip, ZulipError } from '../api/zulip'
import { catchFocus, focusError } from '../app/focus'
import { personByEmail } from '../people/invitation'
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
type Action = 'people.add' | 'people.activate' | 'people.deactivate' | 'people.changeRole' | 'people.reset' | 'people.invite' | 'oidc.remove'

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
    // A row offers a password link or an invitation, so it waits to know which.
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
const name = ref('')
const email = ref('')
const role = ref(String(roles.member))
const link = ref('')
const address = computed(() => chosen.value?.user.emailAddress ?? email.value)
const busy = ref(false)
const error = ref('')
const chosen = ref<Person>()
const action = ref<Action>('people.add')
const roleChanged = computed(() => !!chosen.value && Number(role.value) !== chosen.value.role)
const dirty = computed(() => action.value === 'people.changeRole' ? roleChanged.value : action.value === 'people.add' && !link.value && !!(name.value || email.value || role.value !== String(roles.member)))

// Without passwords the account is all that someone needs. An invitation takes the link's place.
const offer = computed<Action>(() => (!passwords.value && session.email ? 'people.invite' : 'people.reset'))
/** The account that the dialog offers to invite. */
const invited = computed(() => (action.value === 'people.invite' ? chosen.value?.user.userId : undefined))
// Only owners change owners, and make others one.
const roleOptions = computed(() => Object.values(roles).filter((r) => session.owner || r !== roles.owner).map((r) => ({ value: String(r), label: t(roleName(r)) })))
const becomesOwner = computed(() => action.value === 'people.changeRole' && roleChanged.value && Number(role.value) === roles.owner)
const actions = (p: Person): Action[] => p.role === roles.owner && !session.owner ? [] : [
  p.user.active ? 'people.deactivate' : 'people.activate',
  'people.changeRole',
  ...(p.user.active ? [offer.value] : []),
  ...(p.providers.length && p.user.userId !== session.user?.userId ? ['oidc.remove' as const] : []),
]

function begin(key: Action, person?: Person) {
  if (busy.value) return
  action.value = key
  chosen.value = person
  name.value = email.value = link.value = error.value = ''
  role.value = String(person?.role ?? roles.member)
  open.value = true
}

/** After adding someone who got no password link: offers the invitation, or closes if none can be sent. */
async function offerInvitation() {
  passwords.value = false // the server has just shown it
  const added = session.email ? await personByEmail(email.value) : undefined
  if (!open.value) return
  if (!added) {
    open.value = false
    return
  }
  chosen.value = added
  action.value = 'people.invite'
  await nextTick()
  document.querySelector<HTMLElement>('[data-invitation]')?.focus()
}

/** Changes someone in place, so the list stays and the button keeps the focus.
 * The list may have been read again while the dialog was open. */
function change(person: Person, now: Partial<Person>) {
  Object.assign(found.value?.values.find((p) => p.user.userId === person.user.userId) ?? person, now)
}

async function submit() {
  if (busy.value) return
  const person = chosen.value
  if (!person && !name.value.trim()) {
    error.value = 'people.nameError'
    return focusError('#person')
  }
  const userId = person?.user.userId ?? 0
  const params = { path: { userId } }
  busy.value = true
  error.value = ''
  try {
    if (!person || action.value === 'people.reset') {
      const { data, response, error: refusal } = person
        ? await api.POST('/whisperwell/1/people/{userId}/link', { params })
        : await api.POST(path, { body: { name: name.value, email: email.value, role: Number(role.value) } })
      if (data) {
        if (!person) void load()
        if (!open.value) return
        // There is no link while passwords are turned off.
        if (!data.token) return await offerInvitation()
        link.value = location.origin + '/password#' + data.token
        await nextTick()
        document.querySelector<HTMLInputElement>('[data-password-link]')?.focus()
      } else {
        // The server also refuses if the person has just become an owner.
        if (person && response.status === 403) await readPasswords()
        error.value = response.status === 400 && 'name' in ((refusal as { errors?: object } | undefined)?.errors ?? {}) ? 'people.nameWrong' : response.status === 400 ? 'people.emailError' : person && response.status === 403 && !passwords.value ? 'signIn.passwordsOff' : person && response.status === 409 ? 'people.linkRefused' : 'error.save'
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
    error.value = person?.role === roles.owner && e instanceof ZulipError && e.status === 400 ? 'people.lastOwner' : 'error.save'
  } finally {
    busy.value = false
  }
  if (error.value) void focusError('#person')
}
const fieldErrors = ['people.nameError', 'people.nameWrong', 'people.emailError']
</script>

<template>
  <FormRow>
    <FormField :label="t('people.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
    <FormField :label="t('people.show')"><SelectInput v-model="shown" :options="[{ value: 'active', label: t('people.active') }, { value: 'inactive', label: t('people.inactive') }, { value: 'all', label: t('people.all') }]" /></FormField>
    <FormActions><AppButton variant="primary" @click="begin('people.add')">{{ t('people.add') }}</AppButton></FormActions>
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
    <template v-else-if="invited && chosen">
      <p class="wrap-anywhere"><bdi>{{ chosen.user.displayName }}</bdi> · <bdi>{{ chosen.user.emailAddress }}</bdi></p>
      <p data-invitation tabindex="-1" class="mt-3">{{ t('people.inviteText') }}</p>
      <SendEmail class="mt-3" :address :account="invited" />
    </template>
    <form v-else id="person" novalidate @submit.prevent="submit">
      <p v-if="chosen" class="wrap-anywhere"><bdi>{{ chosen.user.displayName }}</bdi> · <bdi>{{ chosen.user.emailAddress }}</bdi></p>
      <template v-else>
        <FormField :label="t('field.name')" :error="['people.nameError', 'people.nameWrong'].includes(error) ? t(error) : ''"><TextInput v-model="name" dir="auto" autocomplete="off" /></FormField>
        <FormField :label="t('signIn.email')" :error="error === 'people.emailError' ? t(error) : ''"><TextInput v-model="email" type="email" dir="ltr" autocomplete="off" /></FormField>
      </template>
      <FormField v-if="!chosen || action === 'people.changeRole'" :class="{ 'mt-3': chosen }" :label="t('people.role')"><SelectInput v-model="role" :options="roleOptions" /></FormField>
      <div v-if="becomesOwner && chosen" class="mt-3 grid gap-3 wrap-anywhere">
        <p>{{ t('people.ownerWarning') }}</p>
        <p v-if="chosen.providers.length">{{ t('people.linkedTo') }} <bdi class="font-bold">{{ chosen.providers.join(', ') }}</bdi></p>
        <p v-else>{{ t('people.notLinked') }}</p>
      </div>
      <p v-if="action === 'oidc.remove'" class="mt-3">{{ t('oidc.adminWarning') }}</p>
      <p role="alert" class="text-accent">{{ error && !fieldErrors.includes(error) ? t(error) : '' }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton v-if="link || invited" @click="open = false">{{ t('action.close') }}</AppButton>
      <template v-else>
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="person" variant="primary" :busy="busy">{{ t(action) }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
