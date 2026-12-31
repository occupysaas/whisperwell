<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { unchosen } from '../ui/search'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import KeepMessages from '../admin/KeepMessages.vue'
import PermissionDialog from '../admin/PermissionDialog.vue'
import { allows, allowedNames, loadGroups, matches, type Group, type Value } from '../people/groups'
import { roles } from '../people/roles'
import { useSessionStore } from '../stores/session'
import AppDialog from '../ui/AppDialog.vue'
import AppButton from '../ui/AppButton.vue'
import AppIcon from '../ui/AppIcon.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormRow from '../ui/FormRow.vue'
import { settingNames } from '../notifications/rules'
import { addressOf } from '../messages/addresses'
import AppPager from '../ui/AppPager.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TabPanel from '../ui/TabPanel.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import ChooseMembers from './ChooseMembers.vue'
import { accepted, check, rights, unchanged, type Stream } from './channel'

defineEmits<{ close: [] }>()
const live = useLiveStore()
const session = useSessionStore()
const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const id = computed(() => Number(route.params.id))
const groups = shallowRef<Group[]>([])
const streams = shallowRef<Stream[]>([])
const members = shallowRef<number[]>([])
const current = computed(() => streams.value.find(c => c.stream_id === id.value))
const own = (c: Stream) => live.channels.get(c.stream_id)
const rightsOf = computed(() => rights(groups.value, live.me, live.role, live.realm))
const may = (c: Stream) => rightsOf.value.forChannel(c, !!own(c)?.subscribed)
const tab = ref('all')
const tabs = computed(() => id.value ? [] : [{ key: 'all', label: t('people.all') }, { key: 'mine', label: t('channels.mine') }])
const query = ref('')
const start = ref(0)
const size = 50
const list = computed(() => streams.value.filter(c => (tab.value === 'all' || own(c)?.subscribed) && matches(c.name + ' ' + c.description, query.value)))
const filtered = computed(() => members.value.filter(person => matches(live.people.get(person) ?? '', query.value)))
const loading = ref(true)
const failed = ref(false)
const error = ref('')
const busy = ref(false)
const mode = ref<'new' | 'edit' | 'add' | 'leave' | 'archive' | 'restrict'>()
const target = shallowRef<Stream>()
const name = ref('')
const description = ref('')
const privateChannel = ref(false)
const history = ref(false)
const picker = useTemplateRef('picker')
const writers = useTemplateRef<InstanceType<typeof PermissionDialog>>('writers')
const names = computed(() => Object.fromEntries(live.people))
const show = (channel?: number) => router.replace(channel ? '/channels/' + channel : '/channels')
let version = 0

async function load() {
  const ticket = ++version
  failed.value = false
  try {
    const [answer, all, roster] = await Promise.all([
      zulip('get', '/streams', { values: { include_all: true, include_default: true } }),
      live.role === roles.guest ? [] : loadGroups(),
      id.value ? zulip('get', '/streams/{stream_id}/members', { path: { stream_id: id.value } }).catch(e => {
        if (!(e instanceof ZulipError)) throw e
        return undefined
      }) : undefined,
    ])
    if (ticket !== version) return
    groups.value = all
    streams.value = answer.streams as unknown as Stream[]
    members.value = roster?.subscribers as number[] ?? []
    if (id.value && (!current.value || !roster)) {
      mode.value = undefined
      await show()
    }
    if (target.value && !streams.value.some(c => c.stream_id === target.value?.stream_id)) mode.value = undefined
  } catch {
    if (ticket !== version) return
    streams.value = []
    members.value = []
    mode.value = undefined
    failed.value = true
  } finally {
    if (ticket === version) loading.value = false
  }
}

watch([tab, query], () => start.value = 0)
watch([id, () => live.ready], () => {
  query.value = error.value = ''
  start.value = 0
  mode.value = undefined
  loading.value = true
  members.value = []
  if (live.ready) void load()
}, { immediate: true })
const changes = ref(0)
// Many can come together, such as when a group is added.
let timer: number | undefined
watch(changes, () => {
  window.clearTimeout(timer)
  timer = window.setTimeout(load, 200)
})
onBeforeUnmount(() => {
  window.clearTimeout(timer)
  version++
})
live.listen({
  restarted() { streams.value = []; members.value = []; mode.value = undefined; changes.value++ },
  event(e) {
    if (e.type === 'stream' && e.op === 'delete') {
      const gone = e.stream_ids as number[]
      streams.value = streams.value.filter(c => !gone.includes(c.stream_id))
      if (target.value && gone.includes(target.value.stream_id)) mode.value = undefined
      if (gone.includes(id.value)) void show()
    }
    if (['stream', 'subscription', 'realm_user', 'user_group', 'realm', 'default_streams'].includes(e.type)) {
      version++
      changes.value++
    }
  },
})

function begin(action: typeof mode.value, c?: Stream) {
  target.value = c
  error.value = ''
  name.value = c?.name ?? ''
  description.value = c?.description ?? ''
  privateChannel.value = c?.invite_only ?? !rightsOf.value.public
  history.value = c?.history_public_to_subscribers ?? false
  mode.value = action
}

async function run(change: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await change()
    mode.value = undefined
  } catch (e) {
    error.value = e instanceof Error && e.message ? e.message : t('error.save')
  } finally {
    await load()
    busy.value = false
  }
}

async function membership(c: Stream, add: boolean, ids = [live.me]) {
  await check(c, t('channels.changed'))
  const principals = ids.length === 1 && ids[0] === live.me ? undefined : ids
  if (!add) return zulip('delete', '/users/me/subscriptions', { values: { subscriptions: [c.name], principals } })
  const answer = await zulip('post', '/users/me/subscriptions', { values: { subscriptions: [{ name: c.name }], principals } })
  if (!accepted(ids, c.name, answer)) throw new Error(t('channels.partial'))
}

function toggle(c: Stream) {
  const joined = own(c)?.subscribed
  if (joined && c.invite_only) begin('leave', c)
  else void run(() => membership(c, !joined))
}

function setting(c: Stream, property: 'pin_to_top' | 'is_muted' | 'desktop_notifications' | 'audible_notifications' | 'email_notifications', value: boolean) {
  void run(() => zulip('patch', '/users/me/subscriptions/{stream_id}', { path: { stream_id: c.stream_id }, values: { property, value } }))
}

/** Whether every message here is told. Without a choice for the channel, the person's own applies. */
const tells = (c: Stream, way: 'screen' | 'sound' | 'email') => !(way === 'sound' && live.settings.notification_sound === 'none') && (own(c)?.[way] ?? live.settings[settingNames[way].all] === true)

const permissions = [
  ['can_send_message_group', 'channels.writers'],
  ['can_move_messages_out_of_channel_group', 'channels.moveOut'],
  ['can_move_messages_within_channel_group', 'channels.moveWithin'],
  ['can_resolve_topics_group', 'permissions.resolve'],
  ['can_delete_any_message_group', 'permissions.deleteAny'],
  ['can_delete_own_message_group', 'permissions.deleteOwn'],
] as const
const setDeleting = computed(() => (live.role ?? 600) <= roles.administrator || (live.realm.can_set_delete_message_policy_group != null
  && allows(groups.value, live.realm.can_set_delete_message_policy_group as Value, live.me)))
async function setPermission(key: string, now: Value, old: Value) {
  await zulip('patch', '/streams/{stream_id}', { path: { stream_id: id.value }, values: { [key]: { new: now, old } } as object })
}
/** What was just chosen, until the server has answered. */
const usual = ref<boolean>()
async function setDefault(c: Stream, value: boolean) {
  usual.value = value
  await run(() => zulip('patch', '/streams/{stream_id}', { path: { stream_id: c.stream_id }, values: { is_default_stream: value } }))
  usual.value = undefined
}

function submit() {
  if (unchosen('#channel-picker')) return
  const c = target.value
  const action = mode.value
  const ids = picker.value?.selected ?? []
  if (action === 'edit' && privateChannel.value && !c?.invite_only) {
    mode.value = 'restrict'
    return
  }
  void run(async () => {
    const shared = !privateChannel.value || history.value
    if (!c) {
      const answer = await zulip('post', '/channels/create', { values: { name: name.value.trim(), description: description.value, invite_only: privateChannel.value, history_public_to_subscribers: shared, subscribers: [live.me, ...ids] } })
      // An open form with changes would ask before leaving.
      mode.value = undefined
      await nextTick()
      return router.push(addressOf({ kind: 'channel', channel: Number(answer.id) }, { name: name.value.trim() }))
    }
    if (action === 'leave') return membership(c, false)
    if (action === 'add') return membership(c, true, ids)
    await check(c, t('channels.changed'))
    const path = { stream_id: c.stream_id }
    if (action === 'archive') return zulip('delete', '/streams/{stream_id}', { path })
    return zulip('patch', '/streams/{stream_id}', { path, values: {
      new_name: name.value.trim() === c.name ? undefined : name.value.trim(),
      description: description.value === c.description ? undefined : description.value,
      is_private: privateChannel.value === c.invite_only ? undefined : privateChannel.value,
      history_public_to_subscribers: shared === c.history_public_to_subscribers ? undefined : shared,
    } })
  })
}
const stale = computed(() => target.value && !streams.value.some(c => c.stream_id === target.value!.stream_id && unchanged(target.value!, c)))
const editing = computed(() => mode.value === 'new' || mode.value === 'edit')
const titles = { new: 'channels.new', edit: 'action.editSettings', add: 'channels.add', leave: 'channels.leave', restrict: 'channels.restrict', archive: 'channels.archive' }
const title = computed(() => mode.value ? t(titles[mode.value]) : '')
const warning = computed(() => mode.value === 'leave' ? t('channels.leaveWarning') : mode.value === 'archive' ? t('channels.archiveWarning') : t('channels.restrictWarning'))
</script>

<template>
  <AppDialog v-model:tab="tab" :open="true" large :title="current?.name ?? t('nav.channels')" :tabs="tabs" @update:open="$emit('close')">
    <template v-if="current" #title><bdi class="tracking-normal normal-case">{{ current.name }}</bdi></template>
    <LoadingSpinner v-if="loading" />
    <EmptyState v-else-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <template v-else>
      <p v-if="!mode && error" role="alert" class="text-accent wrap-anywhere">{{ error }}</p>
      <LoadingSpinner v-if="busy && !mode" />
      <template v-if="current">
        <RouterLink replace to="/channels" class="inline-flex min-h-11 items-center gap-2 font-bold hover:underline"><AppIcon name="back" />{{ t('nav.channels') }}</RouterLink>
        <p v-if="current.description" dir="auto" class="my-3 wrap-anywhere">{{ current.description }}</p>
        <p class="text-muted">{{ t(current.invite_only ? 'channels.private' : 'channels.public') }}</p>
        <p class="text-muted">{{ t(current.history_public_to_subscribers ? 'channels.history' : 'channels.recent') }}</p>
        <div class="my-4 flex flex-wrap items-center gap-2">
          <RouterLink v-if="may(current).read" :to="addressOf({ kind: 'channel', channel: current.stream_id }, { name: current.name })" class="inline-flex min-h-11 items-center gap-2 pe-4 font-bold text-accent hover:underline">{{ t('channels.open') }}<AppIcon name="arrow" /></RouterLink>
          <AppButton v-if="own(current)?.subscribed || may(current).join" :disabled="busy" @click="toggle(current)">{{ t(own(current)?.subscribed ? 'channels.leave' : 'channels.join') }}</AppButton>
          <template v-if="own(current)?.subscribed">
            <AppButton :disabled="busy" @click="setting(current, 'is_muted', !own(current)?.muted)">{{ t(own(current)?.muted ? 'topic.unmute' : 'topic.mute') }}</AppButton>
            <AppButton :disabled="busy" @click="setting(current, 'pin_to_top', !own(current)?.pinned)">{{ t(own(current)?.pinned ? 'channels.unpin' : 'channels.pin') }}</AppButton>
          </template>
          <template v-if="may(current).manage">
            <AppButton :disabled="busy" @click="begin('edit', current)">{{ t('action.editSettings') }}</AppButton>
            <AppButton :disabled="busy" variant="danger" @click="begin('archive', current)">{{ t('channels.archive') }}</AppButton>
          </template>
        </div>
        <div v-if="own(current)?.subscribed" class="mb-4">
          <CheckBox :model-value="tells(current, 'screen')" :disabled="busy" :label="t('channels.notify')" @update:model-value="setting(current, 'desktop_notifications', $event)" />
          <CheckBox :model-value="tells(current, 'sound')" :disabled="busy || live.settings.notification_sound === 'none'" :label="t('channels.sound')" @update:model-value="setting(current, 'audible_notifications', $event)" />
          <CheckBox v-if="session.email" :model-value="tells(current, 'email')" :disabled="busy" :label="t('channels.email')" @update:model-value="setting(current, 'email_notifications', $event)" />
        </div>
        <div v-for="[key, label] in permissions" :key="key" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
          <div class="min-w-0 grow basis-64">
            <p :id="key" class="font-bold">{{ t(label) }}</p>
            <p v-for="(who, i) in allowedNames(live.groups, current[key], names, t)" :key="i"><bdi>{{ who }}</bdi></p>
          </div>
          <AppButton v-if="may(current).manage && (!key.startsWith('can_delete') || setDeleting)" :disabled="busy" :aria-describedby="key" @click="writers?.begin({ key, label: t(label), value: current![key], everyone: true, nobody: true })">{{ t('groups.change') }}</AppButton>
        </div>
        <CheckBox v-if="live.role && live.role <= roles.administrator && !current.invite_only" :model-value="usual ?? current.is_default" :disabled="busy" :label="t('channels.default')" @update:model-value="setDefault(current, $event)" />
        <KeepMessages class="border-t border-hair py-3" :channel="current.stream_id" :value="current.message_retention_days" />
        <h2 class="mt-6 mb-3 text-lg">{{ t('groups.count', { members: members.length }) }}</h2>
        <FormRow>
          <FormField :label="t('groups.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
          <FormActions v-if="may(current).add"><AppButton :disabled="busy" @click="begin('add', current)">{{ t('channels.add') }}</AppButton></FormActions>
        </FormRow>
        <ul>
          <li v-for="person in filtered.slice(start, start + size)" :key="person" class="flex min-h-15 items-center justify-between gap-2 border-t border-hair py-2">
            <bdi :id="`member-${person}`" class="wrap-anywhere">{{ live.people.get(person) || person }}</bdi>
            <AppButton v-if="person !== live.me && may(current).remove" :disabled="busy" :aria-describedby="`member-${person}`" @click="run(() => membership(current!, false, [person]))">{{ t('groups.remove') }}</AppButton>
          </li>
        </ul>
        <AppPager v-model:start="start" :size="size" :total="filtered.length" />
      </template>
      <template v-else-if="!id">
        <FormRow>
          <FormField :label="t('groups.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
          <FormActions v-if="rightsOf.public || rightsOf.private"><AppButton :disabled="busy" variant="primary" @click="begin('new')">{{ t('channels.new') }}</AppButton></FormActions>
        </FormRow>
        <TabPanel v-for="item in tabs" :key="item.key" :tab="item.key">
          <template v-if="item.key === tab">
            <EmptyState v-if="!list.length" quiet :title="t(query ? 'picker.none' : 'channels.empty')" />
            <ul>
              <li v-for="c in list.slice(start, start + size)" :key="c.stream_id" class="flex flex-wrap items-center justify-between gap-2 border-t border-hair py-3">
                <div class="min-w-0 flex-1 wrap-anywhere">
                  <RouterLink replace :to="'/channels/' + c.stream_id" class="inline-flex min-h-6 max-w-full items-center font-bold hover:underline"><bdi :id="`channel-${c.stream_id}`">{{ c.name }}</bdi></RouterLink>
                  <p dir="auto">{{ c.description }}</p>
                  <p class="text-sm text-muted">{{ t(c.invite_only ? 'channels.private' : 'channels.public') }} · {{ t('groups.count', { members: c.subscriber_count }) }}</p>
                </div>
                <AppButton v-if="own(c)?.subscribed || may(c).join" :disabled="busy" :aria-describedby="`channel-${c.stream_id}`" @click="toggle(c)">{{ t(own(c)?.subscribed ? 'channels.leave' : 'channels.join') }}</AppButton>
              </li>
            </ul>
            <AppPager v-model:start="start" :size="size" :total="list.length" />
          </template>
        </TabPanel>
      </template>
    </template>
    <PermissionDialog ref="writers" :all="groups" :names="names" :save="setPermission" @changed="load" />
    <AppDialog v-if="mode" :open="true" :title="title" :dirty="editing && (name !== (target?.name ?? '') || description !== (target?.description ?? ''))" @update:open="mode = undefined">
      <p v-if="target"><bdi>{{ target.name }}</bdi></p>
      <template v-if="editing">
        <FormField :label="t('field.name')"><TextInput v-model="name" dir="auto" /></FormField>
        <FormField :label="t('field.description')"><TextArea v-model="description" dir="auto" /></FormField>
        <CheckBox v-model="privateChannel" :label="t('channels.private')" :disabled="target ? !may(target).read || (target.invite_only ? !rightsOf.public : !rightsOf.private || target.is_default) : !rightsOf.public || !rightsOf.private" />
        <CheckBox v-if="privateChannel" v-model="history" :label="t('channels.history')" />
      </template>
      <h3 v-if="mode === 'new'" class="mt-4 mb-2 font-bold">{{ t('channels.add') }}</h3>
      <ChooseMembers id="channel-picker" v-if="mode === 'new' || mode === 'add'" ref="picker" :groups="groups" :exclude="target ? members : [live.me]" />
      <p v-else-if="!editing">{{ warning }}</p>
      <p role="alert" class="text-accent wrap-anywhere">{{ stale ? t('channels.changed') : error }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton :busy="busy" :disabled="busy || stale || (editing && !name.trim()) || (mode === 'add' && !picker?.selected.length)" :variant="editing || mode === 'add' ? 'primary' : 'danger'" @click="submit">{{ mode === 'edit' ? t('action.save') : title }}</AppButton>
      </template>
    </AppDialog>
  </AppDialog>
</template>
