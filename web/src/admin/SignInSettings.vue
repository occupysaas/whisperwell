<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { useDates } from '../app/dates'
import { catchFocus, focusError } from '../app/focus'
import { groupName, loadGroups, may, type Group } from '../people/groups'
import { held, loadPermissions } from '../people/permissions'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabPanel from '../ui/TabPanel.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'

const { t } = useI18n()
const session = useSessionStore()
const { formatTime } = useDates()
const path = '/whisperwell/1/sign-in-settings'
const saved = ref<Schemas['SignInSettings']>()
const open = ref(false)
const tab = ref('')
/** Domains by the ID of the provider that they trust. */
const domains = ref<Record<string, string>>({})
const decides = ref('')
type Mapping = { key: number; name: string; group: string }
const mappings = ref<Mapping[]>([])
const admins = ref('')
const groups = ref<Group[]>([])
const permissions = ref<string[]>([])
let lastKey = 0
const passwords = ref(true)
const failed = ref(false)
const busy = ref(false)
const message = ref('')
const error = ref('')
const wrong = ref('')
const tried = ref(false)
// Settings can still name a provider that isn't set up any more.
const isolate = (name: string) => `\u2068${name}\u2069`
const withGone = (settings: Schemas['SignInSettings'], ids: string[]) => [
  ...settings.providers.map((p) => ({ ...p, name: isolate(p.name) })),
  ...[...new Set(ids)].filter((id) => !settings.providers.some((p) => p.id === id)).map((id) => ({ id, name: t('signIn.gone', { name: isolate(id) }) })),
]
const trusted = computed(() => saved.value ? withGone(saved.value, saved.value.accountDomains.map((d) => d.provider)) : [])
const text = (settings: Schemas['SignInSettings']) => Object.fromEntries(withGone(settings, settings.accountDomains.map((d) => d.provider))
  .map(({ id }) => [id, settings.accountDomains.filter((d) => d.provider === id).map((d) => d.domain).join('\n')]))
// Until something depends on it, the first provider is as good as one that isn't set up.
const decider = ({ groupsProvider, groups, administratorGroups, providers }: Schemas['SignInSettings']) =>
  groups.length || administratorGroups.length || providers.some((p) => p.id === groupsProvider) ? groupsProvider : providers[0]?.id ?? groupsProvider
const deciders = computed(() => saved.value ? withGone(saved.value, [decider(saved.value)]).map((p) => ({ value: p.id, label: p.name })) : [])
const deciderGone = computed(() => !saved.value?.providers.some((p) => p.id === decides.value))
const problems = { missing: 'signIn.problemMissing', unusable: 'signIn.problemUnusable', userinfo: 'signIn.problemUserinfo', person: 'signIn.problemPerson' }
const trouble = computed(() => saved.value && (saved.value.groups.length || saved.value.administratorGroups.length) ? saved.value.providers.find((p) => p.id === saved.value?.groupsProvider && p.groupsProblem) : undefined)
const rows = (settings: Schemas['SignInSettings']) => settings.groups.map((m) => [m.providerGroup, String(m.groupId)])
const dirty = computed(() => !!saved.value && (JSON.stringify(domains.value) !== JSON.stringify(text(saved.value)) || decides.value !== decider(saved.value) || passwords.value !== saved.value.passwords
  || admins.value !== saved.value.administratorGroups.join('\n')
  || JSON.stringify(mappings.value.map((m) => [m.name, m.group])) !== JSON.stringify(rows(saved.value))))
// Only groups that the server accepts, and those that are connected already.
const isConnected = (id: number) => !!saved.value?.groups.some((m) => m.groupId === id)
const choices = computed(() => groups.value.filter((g) => isConnected(g.id) || (!g.deactivated && !g.direct_subgroup_ids.length && may(groups.value, g, { id: session.user?.userId, permissions: permissions.value })))
  .map((g) => ({ value: String(g.id), label: groupName(g, t) })))
/** Groups that lose their members when this is saved, because a provider begins to decide
 * about them or one of their names there goes away. Empty ones
 * are named too, because this page doesn't see members who are deactivated. */
const emptied = computed(() => {
  if (!saved.value) return []
  const now = saved.value
  const wanted = mappings.value.filter((m) => m.name.trim() && m.group).map((m) => ({ name: m.name.trim(), id: Number(m.group) }))
  const lost = new Set(now.groups.filter((m) => !wanted.some((w) => w.id === m.groupId && w.name === m.providerGroup)).map((m) => m.groupId))
  return groups.value.filter((g) => wanted.some((w) => w.id === g.id) && (decides.value !== now.groupsProvider || !isConnected(g.id) || lost.has(g.id)))
})
// Without a provider, this page is still the way to give the groups back.
const usable = computed(() => !!saved.value && (!!saved.value.providers.length || !!saved.value.accountDomains.length || !saved.value.passwords || !!saved.value.groups.length || !!saved.value.administratorGroups.length))
// An entry without anything in it is left out.
const blank = (m: Mapping) => !m.name.trim() && !m.group
const nameWrong = (m: Mapping) => !blank(m) && (!m.name.trim() || [...m.name.trim()].length > 255)
const groupWrong = (m: Mapping) => !blank(m) && !m.group
// Only someone who came through the provider knows that it works.
const locked = computed(() => !!saved.value?.passwords && !saved.value.viaProvider)

async function load() {
  failed.value = false
  try {
    const [{ data }, all, rights] = await Promise.all([api.GET(path), loadGroups(), loadPermissions()])
    if (data) {
      groups.value = all
      permissions.value = held(rights, all, session.user?.userId)
      saved.value = data
    } else failed.value = true
  } catch {
    failed.value = true
  }
}
onMounted(load)

function start() {
  if (busy.value || !saved.value) return
  const now = saved.value
  domains.value = text(now)
  decides.value = decider(now)
  passwords.value = now.passwords
  mappings.value = rows(now).map(([name = '', group = '']) => ({ key: ++lastKey, name, group }))
  admins.value = now.administratorGroups.join('\n')
  tried.value = false
  wrong.value = message.value = error.value = ''
  open.value = true
}
const tabs = computed(() => [
  { key: 'accounts', label: t('signIn.accounts'), error: wrong.value === 'domains' },
  { key: 'groups', label: t('signIn.groups'), error: wrong.value === 'admins' || tried.value && mappings.value.some((m) => nameWrong(m) || groupWrong(m)) },
])
/** What the page shows. */
const view = computed(() => {
  if (!saved.value) return
  const now = saved.value
  const by = decider(now)
  return {
    domains: Object.entries(text(now)).map(([id, list]) => ({ id, name: trusted.value.find((p) => p.id === id)?.name ?? id, list: list.split('\n').filter(Boolean) })),
    decides: withGone(now, [by]).length > 1 ? withGone(now, [by]).find((p) => p.id === by)?.name : undefined,
    gone: !now.providers.some((p) => p.id === by),
    groups: now.groups.map((m) => ({ from: m.providerGroup, to: groups.value.find((g) => g.id === m.groupId)?.name ?? String(m.groupId) })),
  }
})

async function add() {
  mappings.value.push({ key: ++lastKey, name: '', group: '' })
  await nextTick()
  document.querySelector<HTMLElement>(`[data-mapping="${lastKey}"] input`)?.focus()
}
function remove(key: number) {
  mappings.value = mappings.value.filter((m) => m.key !== key)
  void catchFocus(() => document.querySelector('#mappings > button'))
}

async function save() {
  if (busy.value) return
  wrong.value = error.value = ''
  mappings.value = mappings.value.filter((m) => !blank(m))
  tried.value = true
  if (mappings.value.some((m) => nameWrong(m) || groupWrong(m))) return focusError('#sign-in-settings')
  busy.value = true
  try {
    const { response, error: refusal } = await api.PUT(path, { body: {
      passwords: passwords.value,
      accountDomains: Object.entries(domains.value).flatMap(([provider, list]) => list.split(/[\s,;]+/).filter(Boolean).map((domain) => ({ domain, provider }))),
      groupsProvider: decides.value,
      groups: mappings.value.map((m) => ({ providerGroup: m.name.trim(), groupId: Number(m.group) })),
      emptiedGroups: emptied.value.map((g) => g.id),
      administratorGroups: admins.value.split('\n').map((name) => name.trim()).filter(Boolean),
    } })
    if (response.ok) {
      await load()
      open.value = false
      message.value = 'signIn.saved'
    } else if (response.status === 400) {
      const { errors = {} } = (refusal ?? {}) as { errors?: Record<string, string> }
      // A group may have been deleted since the page was opened.
      if ('passwords' in errors) error.value = 'people.lastOwner'
      else if ('groups' in errors) error.value = 'signIn.groupsWrong'
      else if ('emptiedGroups' in errors) {
        // Someone joined a group meanwhile. Now the page warns about it, and saving again works.
        await load()
        error.value = 'error.save'
      }
      else {
        wrong.value = 'administratorGroups' in errors ? 'admins' : 'domains'
        void focusError('#sign-in-settings')
      }
    } else error.value = response.status === 409 ? 'signIn.allowFirst' : response.status === 403 ? 'signIn.notManaged' : 'error.save'
  } catch {
    error.value = 'error.save'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!saved" />
  <EmptyState v-else-if="!usable" :title="t('signIn.noProvider')" :text="t('signIn.noProviderText')" />
  <div v-else-if="view" class="max-w-xl wrap-anywhere">
    <div class="mb-4 flex flex-wrap items-center gap-4">
      <AppButton @click="start">{{ t('action.editSettings') }}</AppButton>
      <p role="status">{{ message && t(message) }}</p>
    </div>
    <h2 class="mb-3 text-lg">{{ t('signIn.accounts') }}</h2>
    <dl class="mb-6 grid gap-3">
      <div v-for="p in view.domains" :key="p.id">
        <dt class="font-bold">{{ view.domains.length > 1 ? t('signIn.domainsOf', { name: p.name }) : t('signIn.domains') }}</dt>
        <dd v-for="domain in p.list" :key="domain"><bdi>{{ domain }}</bdi></dd>
        <dd v-if="!p.list.length">{{ t('state.none') }}</dd>
      </div>
      <div><dt class="font-bold">{{ t('signIn.allow') }}</dt><dd>{{ t(saved.passwords ? 'state.on' : 'state.off') }}</dd></div>
    </dl>
    <h2 class="mb-3 text-lg">{{ t('signIn.groups') }}</h2>
    <div v-if="trouble?.groupsProblem && trouble.groupsProblemAt" class="mb-4">
      <p class="font-bold">{{ t('signIn.problem', { time: formatTime(trouble.groupsProblemAt) }) }}</p>
      <p>{{ t(problems[trouble.groupsProblem]) }}</p>
    </div>
    <dl class="grid gap-3">
      <div v-if="view.decides"><dt class="font-bold">{{ t('signIn.decides') }}</dt><dd>{{ view.decides }}<p v-if="view.gone" class="text-muted">{{ t('signIn.decidesGone') }}</p></dd></div>
      <div v-for="(m, i) in view.groups" :key="i" class="border-t border-hair pt-3">
        <dt class="font-bold">{{ t('signIn.providerGroup') }}</dt><dd><bdi>{{ m.from }}</bdi></dd>
        <dt class="mt-1 font-bold">{{ t('signIn.ownGroup') }}</dt><dd><bdi>{{ m.to }}</bdi></dd>
      </div>
      <div class="border-t border-hair pt-3">
        <dt class="font-bold">{{ t('signIn.admins') }}</dt>
        <dd v-for="name in saved.administratorGroups" :key="name"><bdi>{{ name }}</bdi></dd>
        <dd v-if="!saved.administratorGroups.length">{{ t('state.none') }}</dd>
      </div>
    </dl>
    <AppDialog v-model:open="open" v-model:tab="tab" wide :title="t('signIn.settings')" :tabs="tabs" :dirty="dirty">
      <form v-if="open" id="sign-in-settings" class="wrap-anywhere" novalidate @submit.prevent="save">
        <TabPanel tab="accounts">
          <FormField v-for="p in trusted.length === 1 ? trusted : []" :key="p.id" :label="t('signIn.domains')" :hint="t('signIn.domainsHint')" :error="wrong === 'domains' ? t('signIn.domainsWrong') : ''">
            <TextArea v-model="domains[p.id]" />
          </FormField>
          <template v-if="trusted.length > 1">
            <h3 class="mb-3 text-lg">{{ t('signIn.domains') }}</h3>
            <p class="mb-2">{{ t('signIn.domainsHint') }}</p>
            <p class="mb-4">{{ t('signIn.domainsTrust') }}</p>
            <FormField v-for="p in trusted" :key="p.id" :label="t('signIn.domainsOf', { name: p.name })" :error="wrong === 'domains' ? t('signIn.domainsWrong') : ''">
              <TextArea v-model="domains[p.id]" />
            </FormField>
          </template>
          <CheckBox v-model="passwords" :disabled="locked" :label="t('signIn.allow')" :hint="t(locked ? 'signIn.allowFirst' : 'signIn.allowHint')" />
        </TabPanel>
        <TabPanel tab="groups">
          <section id="mappings" class="mb-6">
            <p class="mb-4">{{ t('signIn.groupsAbout') }}</p>
            <FormField v-if="deciders.length > 1" :label="t('signIn.decides')" :hint="t(deciderGone ? 'signIn.decidesGone' : 'signIn.decidesHint')">
              <SelectInput v-model="decides" :options="deciders" />
            </FormField>
            <p v-if="!choices.length" class="mb-4"><RouterLink class="inline-flex min-h-11 items-center font-bold text-accent underline" to="/administration/groups">{{ t('groups.add') }}</RouterLink></p>
            <FormRow v-for="(m, i) in mappings" :key="m.key" :data-mapping="m.key" class="border-t border-hair pt-3">
              <FormField :label="t('signIn.providerGroup')" :error="tried && nameWrong(m) ? t('groups.nameWrong') : ''">
                <TextInput v-model="m.name" dir="auto" autocomplete="off" />
              </FormField>
              <FormField :label="t('signIn.ownGroup')" :error="tried && groupWrong(m) ? t('groups.chooseGroup') : ''">
                <SearchInput v-model="m.group" :options="choices" />
              </FormField>
              <FormActions><AppButton :aria-label="`${t('signIn.unmap')}, ${m.name || i + 1}`" @click="remove(m.key)">{{ t('signIn.unmap') }}</AppButton></FormActions>
            </FormRow>
            <AppButton @click="add">{{ t('signIn.map') }}</AppButton>
          </section>
          <FormField :label="t('signIn.admins')" :hint="t('signIn.adminsHint')" :error="wrong === 'admins' ? t('signIn.adminsWrong') : ''">
            <TextArea v-model="admins" />
          </FormField>
        </TabPanel>
        <p role="status" class="mt-3 font-bold">{{ emptied.length ? t('signIn.empties', { names: emptied.map((g) => isolate(g.name)).join(', ') }) : '' }}</p>
        <p role="alert" class="mt-3 font-bold text-accent">{{ error && t(error) }}</p>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="sign-in-settings" variant="primary" :busy="busy">{{ t('action.save') }}</AppButton>
      </template>
    </AppDialog>
  </div>
  <section v-if="saved?.providers.length && !failed" class="mt-10 max-w-xl wrap-anywhere">
    <h2 class="mb-3 text-lg">{{ t('signIn.onServer') }}</h2>
    <p class="mb-4">{{ t('signIn.onServerText') }}</p>
    <ul>
      <li v-for="p in saved.providers" :key="p.id" class="border-t border-hair py-4">
        <p class="font-bold"><bdi>{{ p.name }}</bdi></p>
        <p>{{ t('signIn.claim', { name: isolate(p.groupsClaim) }) }}</p>
        <p>{{ t(p.signOut ? 'signIn.signOutThere' : 'signIn.signOutHere') }}</p>
      </li>
    </ul>
  </section>
</template>
