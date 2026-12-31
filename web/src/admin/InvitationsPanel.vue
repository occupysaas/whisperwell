<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { zulip } from '../api/zulip'
import { useDates } from '../app/dates'
import { lower } from '../i18n'
import { loadGroups, may, type Group } from '../people/groups'
import { problemOf, type Invite } from '../people/invitations'
import { held, loadPermissions } from '../people/permissions'
import { groupsConnected } from '../people/provider'
import { roleName } from '../people/roles'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import AppPager from '../ui/AppPager.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TextInput from '../ui/TextInput.vue'
import InviteForm from './InviteForm.vue'

type Action = 'invitations.again' | 'invitations.copy' | 'invitations.revoke'

const { t } = useI18n()
const { formatTime } = useDates()
const session = useSessionStore()
const editor = useTemplateRef<InstanceType<typeof InviteForm>>('editor')
const size = 25
const all = ref<Invite[]>()
const groups = ref<Group[]>([])
const names = ref<Record<number, string>>({})
const permissions = ref<string[]>([])
const invites = computed(() => permissions.value.includes('can_invite_users_group'))
const shares = computed(() => permissions.value.includes('create_multiuse_invite_group'))
/** Whether links for several people work: they need a provider, or passwords and email. */
const sharing = ref(false)
const failed = ref(false)
const query = ref('')
const start = ref(0)
const message = ref('')
const list = computed(() => (all.value ?? []).filter((i) => !query.value.trim() || lower(i.email ?? '').includes(lower(query.value.trim()))))
const shown = computed(() => list.value.slice(start.value, start.value + size))
watch(query, () => { start.value = 0 })
watch(() => list.value.length, (n) => { if (start.value >= n) start.value = Math.max(0, Math.floor((n - 1) / size) * size) })

let latest = 0
async function load() {
  const mine = ++latest
  failed.value = false
  try {
    const { invites } = await zulip('get', '/invites', {})
    const known = { ...names.value }
    const ids = [...new Set((invites ?? []).map((i) => i.invited_by_user_id!))].filter((id) => !known[id])
    if (ids.length) {
      const { members } = await zulip('get', '/users', { values: { user_ids: ids } })
      for (const m of members ?? []) known[m.user_id!] = m.full_name ?? ''
    }
    if (mine !== latest) return
    names.value = known
    all.value = invites ?? []
  } catch {
    if (mine === latest) failed.value = true
  }
}
async function loadRights() {
  try {
    const [found, rights] = await Promise.all([loadGroups(), loadPermissions()])
    permissions.value = held(rights, found, session.user?.userId)
    void loadChoices(found)
  } catch {
    failed.value = true
  }
}
async function loadChoices(found: Group[]) {
  try {
    const [connected, { data }] = await Promise.all([groupsConnected(), api.GET('/whisperwell/1/oidc')])
    const user = { id: session.user?.userId, permissions: permissions.value }
    groups.value = found.filter((g) => !g.deactivated && !connected.groups.includes(g.id) && may(found, g, user, 'can_add_members_group'))
    sharing.value = !!data?.providers.length || (session.email && !!data?.passwords)
  } catch {
    // People can be invited without them.
  }
}
async function loadAll() {
  await load()
  if (!failed.value) await loadRights()
}
onMounted(loadAll)

function saved(skipped: string) {
  message.value = t('invitations.done') + (skipped ? ' ' + t('invitations.skipped', { addresses: skipped }) : '')
  void load()
}

const open = ref(false)
const chosen = ref<Invite>()
const action = ref<Action>('invitations.again')
const link = ref('')
const busy = ref(false)
const error = ref('')
/** The addresses that the error is about. */
const about = ref('')
const shared = computed(() => !!chosen.value?.is_multiuse)
const texts: Record<Action, string> = { 'invitations.again': 'invitations.newLink', 'invitations.copy': 'invitations.newLink', 'invitations.revoke': 'invitations.revokeText' }
const actions = (i: Invite): Action[] => [
  ...(i.is_multiuse || !session.email || !invites.value ? [] : ['invitations.again' as const]),
  ...((i.is_multiuse ? shares.value : invites.value) ? ['invitations.copy' as const] : []), 'invitations.revoke',
]

function begin(key: Action, of: Invite) {
  if (busy.value) return
  action.value = key
  chosen.value = of
  link.value = error.value = message.value = ''
  open.value = true
  if (of.is_multiuse && key === 'invitations.copy') void run() // it changes nothing
}
async function showLink(address: string, several = shared.value) {
  link.value = address
  action.value = 'invitations.copy'
  if (several && !shared.value) chosen.value = { is_multiuse: true }
  open.value = true
  await nextTick()
  document.querySelector<HTMLInputElement>('[data-invitation-link]')?.focus()
}
function made(address: string) {
  error.value = ''
  void load()
  void showLink(address, true)
}

async function run() {
  const of = chosen.value
  if (busy.value || of?.id === undefined) return
  busy.value = true
  error.value = ''
  try {
    if (action.value === 'invitations.copy') {
      const { data, response } = await api.POST('/whisperwell/1/invitation/{invitationId}/link', { params: { path: { invitationId: of.id } } })
      if (data) await showLink(`${location.origin}/join#${data.token}`)
      else error.value = response.status === 409 ? 'invitations.noLink' : 'invitations.refused'
      return
    }
    const path = { invite_id: of.id }
    if (action.value === 'invitations.again') await zulip('post', '/invites/{invite_id}/resend', { path })
    else if (of.is_multiuse) await zulip('delete', '/invites/multiuse/{invite_id}', { path })
    else await zulip('delete', '/invites/{invite_id}', { path })
    if (action.value === 'invitations.again') message.value = t('invitations.sent')
    open.value = false
    void load()
  } catch (e) {
    const problem = problemOf(e)
    error.value = problem.key
    about.value = problem.addresses
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormRow>
    <FormField :label="t('invitations.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
    <FormActions>
      <AppButton v-if="sharing && shares" @click="editor?.begin(true)">{{ t('invitations.makeLink') }}</AppButton>
      <AppButton v-if="invites" variant="primary" @click="editor?.begin(false)">{{ t('invitations.invite') }}</AppButton>
    </FormActions>
  </FormRow>
  <p role="status" class="wrap-anywhere" :class="{ 'mb-3': message }">{{ message }}</p>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="loadAll">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!all" />
  <EmptyState v-else-if="!list.length" :title="t(all.length ? 'picker.none' : 'invitations.empty')" />
  <ul v-else>
    <li v-for="i in shown" :key="i.id" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
      <div class="min-w-0 grow basis-64">
        <p :id="`invitation-${i.id}`" class="font-bold"><bdi>{{ i.is_multiuse ? t('invitations.shared') : i.email }}</bdi> · {{ t(roleName(i.invited_as!)) }}</p>
        <i18n-t keypath="invitations.by" tag="p" class="text-muted" scope="global"><template #name><bdi>{{ names[i.invited_by_user_id!] ?? i.invited_by_user_id }}</bdi></template></i18n-t>
        <p class="text-muted">{{ i.expiry_date ? t('invitations.until', { time: formatTime(new Date(i.expiry_date * 1000).toISOString()) }) : t('invitations.never') }}</p>
      </div>
      <AppButton v-for="key in actions(i)" :key="key" :aria-describedby="`invitation-${i.id}`" @click="begin(key, i)">{{ t(key) }}</AppButton>
    </li>
  </ul>
  <AppPager v-if="all && !failed" v-model:start="start" :total="list.length" :size="size" />
  <InviteForm ref="editor" :groups="groups" @saved="saved" @link="made" />
  <AppDialog v-model:open="open" :title="t(link ? 'invitations.link' : action)">
    <FormField v-if="link" :label="t('invitations.link')" :hint="t(shared ? 'invitations.sharedText' : 'invitations.linkHint')"><TextInput data-invitation-link :model-value="link" readonly dir="ltr" @focus="($event.target as HTMLInputElement).select()" /></FormField>
    <template v-else>
      <p class="font-bold wrap-anywhere"><bdi>{{ shared ? t('invitations.shared') : chosen?.email }}</bdi></p>
      <LoadingSpinner v-if="shared && action === 'invitations.copy' && busy" />
      <p v-else-if="!shared || action === 'invitations.revoke'" class="mt-3">{{ t(texts[action]) }}</p>
    </template>
    <p role="alert" class="text-accent wrap-anywhere">{{ error && t(error, { addresses: about }) }}</p>
    <template #footer="{ close }">
      <AppButton v-if="link || (shared && action === 'invitations.copy')" @click="open = false">{{ t('action.close') }}</AppButton>
      <template v-else>
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton :variant="action === 'invitations.revoke' ? 'danger' : 'primary'" :busy="busy" @click="run">{{ t(action) }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
