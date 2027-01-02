<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { zulip } from '../api/zulip'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import { addressOf } from '../messages/addresses'
import MessageContent from '../messages/MessageContent.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import NameButton from '../ui/NameButton.vue'
import PersonOnline from './PersonOnline.vue'
import BotMark from '../bots/BotMark.vue'
import { kinds as botKinds } from '../bots/bots'
import PersonPicture from './PersonPicture.vue'
import PersonStatus from './PersonStatus.vue'
import { choicesOf, kinds, leadsTo, peopleOf, shownPerson, type ProfileField, type Said } from './profile'
import ProfileForm from './ProfileForm.vue'
import { roleName } from './roles'

// Shows someone's profile. They can change it here, and administrators everyone's.
interface Person { role: number; is_active: boolean; is_bot: boolean; bot_type?: number | null; delivery_email: string | null; profile_data?: Record<string, Said> }
const { t } = useI18n()
const router = useRouter()
const live = useLiveStore()
const session = useSessionStore()
const { formatDay, formatTime } = useDates()
const form = useId()
const change = useId()
const top = useTemplateRef('top')
const editor = useTemplateRef('editor')
const open = computed({ get: () => shownPerson.value !== undefined, set: (value) => { if (!value) shownPerson.value = undefined } })
const id = computed(() => shownPerson.value ?? 0)
const name = computed(() => live.people.get(id.value) || t('messages.unknown'))
const found = shallowRef<{ user: Person; fields: ProfileField[] }>()
const failed = ref(false)
const editing = ref(false)
const busy = ref(false)
const muting = ref(false)
const muteFailed = ref(false)
let latest = 0
let visit = 0 // counts the cards that were opened
async function load() {
  const mine = ++latest
  failed.value = false
  if (!id.value) return
  try {
    const [{ user }, { custom_fields: fields }] = await Promise.all([
      zulip('get', '/users/{user_id}', { path: { user_id: id.value }, values: { include_custom_profile_fields: true, client_gravatar: false } }),
      zulip('get', '/realm/profile_fields', {}),
    ])
    if (mine === latest) found.value = { user: user as unknown as Person, fields: fields as unknown as ProfileField[] }
  } catch {
    if (mine === latest) failed.value = true
  }
}
watch(id, (now, before) => {
  visit++
  muteFailed.value = false
  found.value = undefined
  editing.value = busy.value = false
  void load()
  if (now && before) void nextTick(() => top.value?.focus()) // what was chosen to come here is gone
}, { immediate: true })
live.listen({
  event(event) {
    const person = event.person as { user_id: number } | undefined
    if (!editing.value && (event.type === 'realm_user' ? person?.user_id === id.value : event.type === 'custom_profile_fields')) void load()
  },
  restarted: () => { if (!editing.value) void load() },
})

const said = (f: ProfileField) => found.value?.user.profile_data?.[f.id]
const rows = computed(() => found.value?.fields.filter((f) => said(f)?.value && !(f.type === kinds.people && !peopleOf(said(f)).length)).map((f) => {
  const { value, rendered_value: html } = said(f)!
  const text = f.type === kinds.choice ? choicesOf(f).find((c) => c.value === value)?.label ?? '' : f.type === kinds.date ? formatDay(`${value}T00:00`) : value
  return { field: f, html, text, link: leadsTo(f, value, live.sites), people: f.type === kinds.people ? peopleOf(said(f)) : [] }
}) ?? [])
const mayChange = computed(() => !!found.value?.fields.length && !found.value.user.is_bot && (id.value === live.me ? found.value.fields.some((f) => f.editable_by_user || session.administrator) : session.administrator))
const seen = computed(() => live.seen.get(id.value))

async function edit() {
  latest++ // a new answer must not change what the form started with
  editing.value = true
  await nextTick()
  document.getElementById(form)?.querySelector<HTMLElement>(':is(input, select, textarea):not(:disabled)')?.focus()
}
async function done(saved: boolean) {
  const mine = visit
  await load() // also for what was missed meanwhile
  if (mine !== visit) return
  if (saved && failed.value) found.value = undefined // what it shows is no longer true
  editing.value = busy.value = false
  await nextTick()
  document.getElementById(change)?.focus()
}
async function mute() {
  if (muting.value) return
  const mine = visit
  muting.value = true
  muteFailed.value = false
  try {
    await live.mute(id.value, !live.muted.has(id.value))
  } catch {
    if (mine === visit) muteFailed.value = true
  }
  muting.value = false
}
async function write() {
  const to = addressOf({ kind: 'direct', people: [id.value] })
  open.value = false
  await router.push(to)
}
</script>

<template>
  <AppDialog v-model:open="open" :title="name" :dirty="editing && !!editor?.dirty">
    <template #title><bdi class="wrap-anywhere normal-case tracking-normal">{{ name }}</bdi></template>
    <div ref="top" tabindex="-1" class="outline-none">
      <EmptyState v-if="failed && !found" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-else-if="!found" />
      <ProfileForm v-else-if="editing" :id="form" ref="editor" v-model:busy="busy" :person="id" :fields="found.fields" :said="found.user.profile_data ?? {}" @saved="done(true)" />
      <template v-else>
        <div class="flex flex-wrap items-center gap-4">
          <PersonPicture :id="id" :name="name" class="size-24 shrink-0 text-4xl" />
          <div class="min-w-0 grow basis-40 wrap-anywhere">
            <p><template v-if="found.user.is_bot"><BotMark :id="id" /> </template>{{ t(roleName(found.user.role)) }}<template v-if="!found.user.is_active"> · {{ t('people.inactive') }}</template></p>
            <p v-if="found.user.bot_type === botKinds.outgoing" class="text-muted">{{ t('bots.leaves') }}</p>
            <p v-if="live.online.has(id)" class="flex items-center gap-2"><PersonOnline :id="id" /><span aria-hidden="true">{{ t('presence.online') }}</span></p>
            <p v-else-if="seen" class="text-muted">{{ t('presence.seen', { when: formatTime(new Date(seen * 1000).toISOString()) }) }}</p>
            <p v-if="found.user.delivery_email"><a :href="`mailto:${found.user.delivery_email}`" class="underline"><bdi>{{ found.user.delivery_email }}</bdi></a></p>
            <PersonStatus :id="id" full />
            <p v-if="live.muted.has(id)" class="text-muted">{{ t('profile.muted') }}</p>
          </div>
        </div>
        <div role="alert"><p v-if="muteFailed" class="mt-3 font-bold text-accent">{{ t('error.save') }}</p></div>
        <dl v-if="rows.length" class="mt-4 grid gap-3 border-t border-hair pt-4">
          <div v-for="r in rows" :key="r.field.id" class="min-w-0 wrap-anywhere">
            <dt class="text-sm text-muted"><bdi>{{ r.field.name }}</bdi></dt>
            <dd>
              <MessageContent v-if="r.html" :me="live.me" :html="r.html" />
              <a v-else-if="r.link" :href="r.link" target="_blank" rel="noopener noreferrer" class="text-accent underline"><bdi>{{ r.text }}</bdi></a>
              <ul v-else-if="r.people.length" class="flex flex-wrap gap-x-4">
                <li v-for="one in r.people" :key="one"><NameButton class="min-h-11 underline" @click="shownPerson = one"><bdi>{{ live.people.get(one) || t('messages.unknown') }}</bdi></NameButton></li>
              </ul>
              <bdi v-else>{{ r.text }}</bdi>
            </dd>
          </div>
        </dl>
      </template>
    </div>
    <template #footer="{ close }">
      <template v-if="editing">
        <AppButton :disabled="busy" @click="done(false)">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="primary" type="submit" :form="form" :busy="busy">{{ t('action.save') }}</AppButton>
      </template>
      <template v-else>
        <AppButton v-if="found && id !== live.me" :busy="muting" @click="mute">{{ t(live.muted.has(id) ? 'profile.unmute' : 'profile.mute') }}</AppButton>
        <AppButton v-if="mayChange" :id="change" @click="edit">{{ t('profile.change') }}</AppButton>
        <AppButton v-if="found?.user.is_active && id !== live.me" variant="primary" @click="write">{{ t('profile.write') }}</AppButton>
        <AppButton v-else @click="close">{{ t('action.close') }}</AppButton>
      </template>
    </template>
  </AppDialog>
</template>
