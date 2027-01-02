<script setup lang="ts">
import { computed, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { catchFocus } from '../app/focus'
import { useLiveStore } from '../live/live'
import { roles } from '../people/roles'
import PersonPicture from '../people/PersonPicture.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import BotDialog from './BotDialog.vue'
import SlackDialog from './SlackDialog.vue'
import { kindName, kinds, mayMake, type Bot } from './bots'

// The bots of the person who is signed in. With `all`, those of everybody, for administrators.
const props = defineProps<{ all?: boolean }>()
const { t, locale } = useI18n()
const live = useLiveStore()
const found = ref<Bot[]>()
const failed = ref(false)
const problem = ref('')
const busy = ref(false)
const doomed = ref<Bot>()
const dialog = useTemplateRef('dialog')
const slack = useTemplateRef('slack')
const root = useTemplateRef<HTMLElement>('root')
let latest = 0
async function load() {
  const mine = ++latest
  failed.value = false
  try {
    const { members } = await zulip('get', '/users', {}) as unknown as { members: (Bot & { is_bot: boolean })[] }
    if (mine === latest) found.value = members.filter((p) => p.is_bot && !live.serverBots.has(p.user_id))
  } catch {
    if (mine === latest) failed.value = true
  }
}
void load()
live.listen({
  event: (event) => {
    const id = (event.person as { user_id?: number } | undefined)?.user_id
    if (event.type === 'realm_user' && id && (live.bots.has(id) || found.value?.some((b) => b.user_id === id))) void load()
  },
  restarted: () => void load(),
})
const bots = computed(() => found.value?.filter((b) => props.all || b.bot_owner_id === live.me)
  .sort((a, b) => Number(b.is_active) - Number(a.is_active) || a.full_name.localeCompare(b.full_name, locale.value)))
/** Only owners change a bot that is an owner itself. */
const mine = (b: Bot) => live.role === roles.owner || b.role !== roles.owner
const about = (b: Bot) => [t(kindName(b.bot_type)), props.all && b.bot_owner_id && t('bots.owner', { name: `\u2068${live.people.get(b.bot_owner_id) || b.bot_owner_id}\u2069` }), !b.is_active && t('people.inactive')].filter(Boolean).join(' · ')

async function change(work: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  problem.value = ''
  try {
    await work()
    await load()
    doomed.value = undefined
  } catch (error) {
    problem.value = t(error instanceof ZulipError && error.message.startsWith('There is already an active bot named') ? 'bots.nameTaken' : 'error.save')
  }
  busy.value = false
}
const activate = (b: Bot) => change(() => zulip('post', '/users/{user_id}/reactivate', { path: { user_id: b.user_id } }))
const deactivate = () => change(() => zulip('delete', '/bots/{bot_id}', { path: { bot_id: doomed.value!.user_id } }))
/** The button that opened a dialog can be gone. */
const back = () => void catchFocus(() => root.value?.querySelector('button'))
</script>

<template>
  <div ref="root" class="max-w-3xl">
    <p>{{ t('bots.about') }}</p>
    <div v-if="mayMake(live).length" class="my-4"><AppButton variant="primary" @click="dialog?.begin('create')">{{ t('bots.create') }}</AppButton></div>
    <div role="alert"><p v-if="problem && !doomed" class="my-3 font-bold text-accent">{{ problem }}</p></div>
    <EmptyState v-if="failed && !found" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!bots" />
    <EmptyState v-else-if="!bots.length" :title="t('bots.empty')" />
    <ul v-else>
      <li v-for="b in bots" :key="b.user_id" class="flex flex-wrap items-center gap-3 border-t border-hair py-3 wrap-anywhere">
        <PersonPicture :id="b.user_id" :name="b.full_name" class="size-10 shrink-0" />
        <div class="min-w-0 grow basis-52">
          <p class="font-bold"><bdi :id="`bot-${b.user_id}`">{{ b.full_name }}</bdi></p>
          <p class="text-sm text-muted">{{ about(b) }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <!-- One that is off, too: its name can be what keeps it from being turned on. -->
          <AppButton v-if="live.role !== roles.guest && mine(b)" :disabled="busy" :aria-describedby="`bot-${b.user_id}`" @click="dialog?.begin('edit', b)">{{ t('bots.edit') }}</AppButton>
          <template v-if="b.is_active && mine(b)">
            <AppButton v-if="live.role !== roles.guest" :disabled="busy" :aria-describedby="`bot-${b.user_id}`" @click="dialog?.begin('key', b)">{{ t('bots.newKey') }}</AppButton>
            <AppButton v-if="live.role !== roles.guest && b.bot_type === kinds.general" :disabled="busy" :aria-describedby="`bot-${b.user_id}`" @click="slack?.begin(b)">{{ t('bots.slack') }}</AppButton>
            <AppButton :disabled="busy" :aria-describedby="`bot-${b.user_id}`" @click="problem = ''; doomed = b">{{ t('people.deactivate') }}</AppButton>
          </template>
          <AppButton v-else-if="!b.is_active && mine(b) && mayMake(live).includes(b.bot_type)" :disabled="busy" :aria-describedby="`bot-${b.user_id}`" @click="activate(b)">{{ t('people.activate') }}</AppButton>
        </div>
      </li>
    </ul>
    <BotDialog ref="dialog" :bots="found" @saved="load" @closed="back" />
    <SlackDialog ref="slack" @closed="back" />
    <AppDialog :open="!!doomed" :title="t('people.deactivate')" @close="back" @update:open="doomed = undefined">
      <p class="wrap-anywhere"><bdi class="font-bold">{{ doomed?.full_name }}</bdi></p>
      <p class="mt-3">{{ t('bots.deactivateText') }}</p>
      <div role="alert"><p v-if="problem" class="mt-3 font-bold text-accent">{{ problem }}</p></div>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :busy="busy" @click="deactivate">{{ t('people.deactivate') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
