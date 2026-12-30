<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { zulip, ZulipError } from '../api/zulip'
import { focusError } from '../app/focus'
import { allowedNames, groupName, may, settings, sorted, useful, within, type Group, type Setting, type Value } from '../people/groups'
import ManagedBy from '../people/ManagedBy.vue'
import { useNames } from '../people/names'
import { permissionLabels } from '../people/permissions'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import AppPager from '../ui/AppPager.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SearchInput from '../ui/SearchInput.vue'
import TabPanel from '../ui/TabPanel.vue'
import { people } from '../ui/sources'
import GroupForm from './GroupForm.vue'
import PermissionDialog from './PermissionDialog.vue'

// Everything about one group. Each change is saved at once.
const props = defineProps<{ group: Group; all: readonly Group[]; permissions: readonly string[]; managed: boolean; provider: string }>()
const emit = defineEmits<{ changed: [] }>()
const open = defineModel<boolean>('open', { required: true })
const { t, locale } = useI18n()
const session = useSessionStore()
const editor = useTemplateRef<InstanceType<typeof GroupForm>>('editor')
const permission = useTemplateRef<InstanceType<typeof PermissionDialog>>('permission')
const size = 25
const start = ref(0)
const tab = ref('')
const page = ref<Schemas['PeoplePage']>()
const status = ref<'loading' | 'ready' | 'missing' | 'failed'>('loading')
const person = ref('')
const name = ref('')
const inside = ref('')
/** What the server is working on. */
const busy = ref('')
const error = ref('')
const message = ref('')
const { names, learn } = useNames()
let latest = 0

const user = computed(() => ({ id: session.user?.userId, permissions: props.permissions }))
const manages = computed(() => may(props.all, props.group, user.value))
const adds = computed(() => !props.managed && may(props.all, props.group, user.value, 'can_add_members_group'))
const takes = (id: number) => !props.managed && may(props.all, props.group, user.value, 'can_remove_members_group', ...(id === session.user?.userId ? ['can_leave_group' as const] : []))
const subgroups = computed(() => sorted(props.all.filter((g) => props.group.direct_subgroup_ids.includes(g.id)), locale.value))
// A group that has this one inside would make a circle.
const choices = computed(() => sorted(props.all.filter((g) => useful(g) && !g.deactivated && !props.group.direct_subgroup_ids.includes(g.id) && !within(props.all, [g.id]).has(props.group.id)), locale.value)
  .map((g) => ({ value: String(g.id), label: groupName(g, t) })))
const tabs = computed(() => [
  { key: 'members', label: t('groups.members') },
  { key: 'inside', label: t('groups.inside') },
  ...(props.group.is_system_group ? [] : [{ key: 'permissions', label: t('groups.permissions') }]),
])
const labels: Record<Setting, string> = {
  can_manage_group: 'groups.canManage', can_add_members_group: 'groups.canAdd', can_remove_members_group: 'groups.canRemove', can_join_group: 'groups.canJoin', can_leave_group: 'groups.canLeave',
}
const label = (setting: Setting) => t(labels[setting])
const nameOf = (id: number) => {
  const found = props.all.find((g) => g.id === id)
  return found ? groupName(found, t) : String(id)
}
/** Who may do it, one name each. */
const allowed = (setting: Setting) => allowedNames(props.all, props.group[setting], names.value, t)
const save = (key: string, now: Value, old: Value) => zulip('patch', '/user_groups/{user_group_id}', { ...at.value, values: { [key]: { new: now, old } } })

async function load() {
  const mine = ++latest
  status.value = 'loading'
  try {
    const { data, response } = await api.GET('/whisperwell/1/group/{groupId}/member', {
      params: { path: { groupId: props.group.id }, query: { startAt: start.value, maxResults: size } },
    })
    if (mine !== latest) return
    // The last person on a page can be gone.
    if (data && !data.values.length && start.value) return void (start.value = Math.max(0, start.value - size))
    page.value = data
    status.value = data ? 'ready' : response.status === 404 ? 'missing' : 'failed'
  } catch {
    if (mine === latest) status.value = 'failed'
  }
}
watch(start, load)
watch(tab, () => { message.value = error.value = '' })
watch(open, (shown) => {
  if (!shown) return
  person.value = inside.value = error.value = message.value = ''
  if (start.value) start.value = 0
  else void load()
}, { immediate: true })

watch(() => props.group, (group) => learn(settings.map((s) => group[s])), { immediate: true })

type Use = { supergroup_ids?: number[]; group_id?: number; channel_id?: number; type: string; settings?: string[] }
/** Says where the group is used. The server leaves out channels that this person doesn't know of. */
async function inUse(uses: Use[]) {
  const channels = await Promise.all(uses.flatMap((u) => u.channel_id ?? []).map((id) => zulip('get', '/streams/{stream_id}', { path: { stream_id: id } }).then((a) => '#' + a.stream!.name, () => `#${id}`)))
  const places = [
    ...[...new Set(uses.flatMap((u) => u.supergroup_ids ?? u.group_id ?? []))].map(nameOf), ...channels,
    ...uses.filter((u) => u.type === 'realm').flatMap((u) => u.settings ?? []).map((s) => t(permissionLabels[s] ?? s)),
  ]
  return places.length ? t('groups.inUse', { names: places.map((p) => `\u2068${p}\u2069`).join(', ') }) : t('groups.inUseHidden')
}

/** Runs one change. What it returns is said afterwards. */
async function run(key: string, change: () => Promise<string>) {
  if (busy.value) return
  busy.value = key
  error.value = message.value = ''
  try {
    message.value = await change()
    emit('changed')
  } catch (e) {
    error.value = e instanceof ZulipError && e.code === 'CANNOT_DEACTIVATE_GROUP_IN_USE' ? await inUse(e.data.objections as Use[]) : t('groups.refused')
  } finally {
    busy.value = ''
  }
}
const at = computed(() => ({ path: { user_group_id: props.group.id } }))

function addPerson() {
  if (!person.value) {
    error.value = t('groups.choose')
    return focusError('#group-person')
  }
  void run('person', async () => {
    await zulip('post', '/user_groups/{user_group_id}/members', { ...at.value, values: { add: [Number(person.value)] } })
    person.value = ''
    await load()
    return t('groups.added', { name: name.value })
  })
}
const removePerson = (id: number, who: string) => run(`person-${id}`, async () => {
  await zulip('post', '/user_groups/{user_group_id}/members', { ...at.value, values: { delete: [id] } })
  await load()
  return t('groups.removed', { name: who })
})
function addGroup() {
  if (!inside.value) {
    error.value = t('groups.chooseGroup')
    return focusError('#group-inside')
  }
  void run('group', async () => {
    const added = nameOf(Number(inside.value))
    await zulip('post', '/user_groups/{user_group_id}/subgroups', { ...at.value, values: { add: [Number(inside.value)] } })
    inside.value = ''
    return t('groups.added', { name: added })
  })
}
const removeGroup = (id: number) => run(`group-${id}`, async () => {
  await zulip('post', '/user_groups/{user_group_id}/subgroups', { ...at.value, values: { delete: [id] } })
  return t('groups.removed', { name: nameOf(id) })
})
const setActive = (active: boolean) => run('active', async () => {
  if (active) await zulip('patch', '/user_groups/{user_group_id}', { ...at.value, values: { deactivated: false } })
  else await zulip('post', '/user_groups/{user_group_id}/deactivate', at.value)
  return ''
})
</script>

<template>
  <AppDialog v-model:open="open" v-model:tab="tab" large :title="groupName(group, t)" :tabs="tabs" :dirty="!!person || !!inside">
    <template #title><bdi class="tracking-normal normal-case">{{ groupName(group, t) }}</bdi></template>
    <div class="mb-4 wrap-anywhere">
      <p v-if="group.is_system_group">{{ t('groups.builtIn') }}</p>
      <p v-else-if="group.description" class="whitespace-pre-line" dir="auto">{{ group.description }}</p>
      <p v-if="group.deactivated" class="font-bold">{{ t('people.inactive') }}</p>
      <div v-if="managed">
        <ManagedBy class="font-bold" :provider="provider" />
        <p>{{ t('groups.managedText') }}</p>
      </div>
    </div>
    <div v-if="manages" class="mb-4 flex flex-wrap gap-2">
      <AppButton @click="editor?.begin(group)">{{ t('groups.edit') }}</AppButton>
      <AppButton v-if="group.deactivated" :busy="busy === 'active'" @click="setActive(true)">{{ t('groups.activate') }}</AppButton>
      <AppButton v-else-if="!managed" :busy="busy === 'active'" @click="setActive(false)">{{ t('groups.deactivate') }}</AppButton>
    </div>
    <p role="status" class="font-bold wrap-anywhere" :class="{ 'mb-3': message }">{{ message }}</p>
    <p role="alert" class="font-bold text-accent wrap-anywhere" :class="{ 'mb-3': error }">{{ error }}</p>
    <TabPanel tab="members">
      <form v-if="adds" id="group-person" novalidate @submit.prevent="addPerson">
        <FormRow>
          <FormField :label="t('field.person')">
            <SearchInput v-model="person" people clearable :search="people" @choose="name = $event.name ?? ''" />
          </FormField>
          <FormActions><AppButton type="submit" variant="primary" :busy="busy === 'person'">{{ t('groups.addPerson') }}</AppButton></FormActions>
        </FormRow>
      </form>
      <p v-if="subgroups.length" class="mb-3 text-muted">{{ t('groups.direct') }}</p>
      <EmptyState v-if="status === 'missing'" :title="t('groups.missing')" />
      <EmptyState v-else-if="status === 'failed'" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-else-if="status === 'loading' || !page" />
      <EmptyState v-else-if="!page.values.length" quiet :title="t('groups.empty')" />
      <ul v-else>
        <li v-for="{ user: one } in page.values" :key="one.userId" class="flex flex-wrap items-center gap-2 border-t border-hair py-2 wrap-anywhere">
          <p class="min-w-0 grow"><bdi :id="`member-${one.userId}`">{{ one.displayName }}</bdi> · <bdi>{{ one.emailAddress }}</bdi></p>
          <AppButton v-if="takes(one.userId)" :busy="busy === `person-${one.userId}`" :aria-describedby="`member-${one.userId}`" @click="removePerson(one.userId, one.displayName)">{{ t('groups.removePerson') }}</AppButton>
        </li>
      </ul>
      <AppPager v-if="page && status === 'ready'" v-model:start="start" :total="page.total" :size="size" />
    </TabPanel>
    <TabPanel tab="inside">
      <p class="mb-4">{{ t('groups.insideText') }}</p>
      <form v-if="adds" id="group-inside" novalidate @submit.prevent="addGroup">
        <FormRow>
          <FormField :label="t('groups.group')"><SearchInput v-model="inside" clearable :options="choices" /></FormField>
          <FormActions><AppButton type="submit" variant="primary" :busy="busy === 'group'">{{ t('groups.addGroup') }}</AppButton></FormActions>
        </FormRow>
      </form>
      <EmptyState v-if="!subgroups.length" quiet :title="t('groups.insideEmpty')" />
      <ul v-else>
        <li v-for="g in subgroups" :key="g.id" class="flex flex-wrap items-center gap-2 border-t border-hair py-2 wrap-anywhere">
          <bdi :id="`inside-${g.id}`" class="min-w-0 grow">{{ groupName(g, t) }}</bdi>
          <AppButton v-if="manages" :busy="busy === `group-${g.id}`" :aria-describedby="`inside-${g.id}`" @click="removeGroup(g.id)">{{ t('groups.takeOut') }}</AppButton>
        </li>
      </ul>
    </TabPanel>
    <TabPanel v-if="!group.is_system_group" tab="permissions">
      <p class="mb-4">{{ t('groups.permissionsText') }}</p>
      <ul>
        <li v-for="s in settings" :key="s" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
          <div class="min-w-0 grow">
            <p :id="`permission-${s}`" class="font-bold">{{ label(s) }}</p>
            <p v-for="(who, i) in allowed(s)" :key="i"><bdi>{{ who }}</bdi></p>
          </div>
          <AppButton v-if="manages" :aria-describedby="`permission-${s}`" @click="permission?.begin({ key: s, label: label(s), value: group[s], everyone: s === 'can_leave_group', nobody: true })">{{ t('groups.change') }}</AppButton>
        </li>
      </ul>
    </TabPanel>
    <GroupForm ref="editor" :all="all" @saved="emit('changed')" />
    <PermissionDialog ref="permission" :all="all" :names="names" :save="save" @changed="emit('changed')" />
  </AppDialog>
</template>
