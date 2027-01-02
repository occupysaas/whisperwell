<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { forms } from './messages/programs'
import { announcement } from './app/announce'
import AppSidebar from './app/AppSidebar.vue'
import { keyOf, press, useShortcuts, useShortcutStore } from './app/shortcuts'
import { others, viewAt } from './messages/addresses'
import { useLiveStore } from './live/live'
import type { Unread } from './live/unread'
import { shownPerson } from './people/profile'
import { picture } from './messages/pictures'
import { afterOpen, byName, useInbox } from './navigation/inbox'
import { useNames } from './navigation/names'
import { useNotifications } from './notifications/tell'
import { hasUnsaved } from './app/unsaved'
import { collator, languages, type Locale } from './i18n'
import { useLocaleStore } from './stores/locale'
import { useSessionStore } from './stores/session'
import { themes, useThemeStore } from './stores/theme'
import AppButton from './ui/AppButton.vue'
import AppDialog from './ui/AppDialog.vue'
import ChoiceMenu from './ui/ChoiceMenu.vue'
import EmptyState from './ui/EmptyState.vue'
import IconButton from './ui/IconButton.vue'

const FormDialog = defineAsyncComponent(() => import('./messages/FormDialog.vue'))
const AccountDialog = defineAsyncComponent(() => import('./account/AccountDialog.vue'))
const ChannelsDialog = defineAsyncComponent(() => import('./channels/ChannelsDialog.vue'))
const AdminDialog = defineAsyncComponent(() => import('./admin/AdminDialog.vue'))

const NewMessageDialog = defineAsyncComponent(() => import('./writing/NewMessageDialog.vue'))
const PersonCard = defineAsyncComponent(() => import('./people/PersonCard.vue'))
const PictureDialog = defineAsyncComponent(() => import('./messages/PictureDialog.vue'))
const ShortcutsDialog = defineAsyncComponent(() => import('./app/ShortcutsDialog.vue'))
const StatusDialog = defineAsyncComponent(() => import('./account/StatusDialog.vue'))
const SwitchDialog = defineAsyncComponent(() => import('./navigation/SwitchDialog.vue'))

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const locale = useLocaleStore()
const theme = useThemeStore()
const session = useSessionStore()
useNotifications()
const signedIn = computed(() => session.status === 'signedIn')
/** The page takes the whole window, and scrolls inside. */
const fills = computed(() => !!route.meta.fills && session.status !== 'failed')
const reload = () => location.reload()
const language = computed<Locale>({ get: () => locale.locale, set: locale.choose })
const languageOptions = computed(() => languages.map((l) => ({ value: l.code, label: l.name, lang: l.code }))
  .sort((a, b) => collator.value.compare(a.label, b.label)))
const themeNames = { system: 'theme.system', light: 'theme.light', dark: 'theme.dark' }
const themeOptions = computed(() => themes.map((value) => ({ value, label: t(themeNames[value]) })))
const menuOpen = ref(false)
const switching = ref(false)
const helping = ref(false)
const writingNew = ref(false)
function openNew() {
  menuOpen.value = false
  writingNew.value = true
}
function openSwitch() {
  menuOpen.value = false
  switching.value = true
}
const openSearch = () => {
  if (route.fullPath === '/search') document.querySelector<HTMLElement>('main form[role=search] input')?.focus()
  else void router.push('/search')
}
// Keys that work on every page. A view adds its own.
const keys = useShortcutStore()
const inbox = useInbox()
const live = useLiveStore()
const { address } = useNames()
/** Goes to what is unread after the open conversation, and at the end to the first. */
function nextUnread(all: Unread[]) {
  const view = route.meta.fills ? viewAt(route.params, route.query)?.view : undefined
  const open = view?.kind === 'direct' ? { ...view, people: others(view.people, live.me) } : view
  const next = afterOpen(all, open, [...live.channels.values()].sort(byName).map((c) => c.id))
  void router.push(next ? address(next.view) : '/')
}
useShortcuts({
  search: openSearch,
  help: () => (helping.value = true),
  compose: openNew,
  inbox: () => void router.push('/'),
  unreadTopic: () => nextUnread(inbox.channels.value.flatMap((c) => c.topics)),
  unreadDirect: () => nextUnread(inbox.direct.value),
})
function onKey(event: KeyboardEvent) {
  if (!signedIn.value || (keys.on && press(event))) return
  if (!(event.ctrlKey || event.metaKey) || event.altKey || keyOf(event) !== 'K') return
  event.preventDefault()
  if (!document.querySelector('dialog[open]')) openSwitch()
}
addEventListener('keydown', onKey)
onBeforeUnmount(() => removeEventListener('keydown', onKey))
const skip = () => document.getElementById('main')?.focus()

watch([() => route.meta.title, language], ([title]) => {
  if (route.meta.fills) return // the view names the tab
  document.title = title ? `${t(title)} · Whisperwell` : 'Whisperwell'
}, { immediate: true, flush: 'post' })

// When the session ends, ask to sign in and then come back here.
watch(() => session.status, (status) => {
  if (status === 'signedOut' && route.matched.length > 0 && !route.meta.public) void router.push({ path: '/sign-in', query: { to: route.fullPath } })
})

const accountOptions = computed(() => [
  { value: 'account', label: t('account.title') },
  { value: 'status', label: t('status.set') },
  { value: 'keys', label: t('keys.title') },
  ...(session.administrator ? [{ value: 'administration', label: t('admin.title') }] : []),
  { value: 'signOut', label: t('account.signOut') },
])
const signOutFailed = ref(false)
const saying = ref(false)
const said = ref(false) // the dialog, with all emoji, is only made once it's wanted
async function useAccount(choice: string) {
  signOutFailed.value = false
  if (choice === 'status') return void (said.value = saying.value = true)
  if (choice === 'keys') return void (helping.value = true)
  if (choice !== 'signOut') return router.push('/' + choice)
  const { done, url } = await session.signOut()
  signOutFailed.value = !done
  if (done && url) location.assign(url)
}

// The large dialogs have addresses. Closing one goes back to the page below it.
let below = '/'
// It stays afterwards, so that it can give the focus back.
const pictured = ref(false)
const asked = ref(false) // about a person
const formed = ref(false) // a form of a program
watch(forms, (all) => (formed.value ||= all.length > 0))
watch(shownPerson, (one) => (asked.value ||= !!one))
watch(picture, (one) => (pictured.value ||= !!one))
watch(() => route.fullPath, () => (picture.value = undefined))
const closeDialog = () => route.meta.dialog && router.push(below)

// Ask before unsaved changes are lost, by going to another page or closing the tab.
const leaving = ref(false)
let answer: ((leave: boolean) => void) | undefined
router.beforeEach((to, from) => {
  if (to.path === from.path || !hasUnsaved()) return
  answer?.(false)
  leaving.value = true
  return new Promise<boolean>((resolve) => (answer = resolve))
})
function reply(leave: boolean) {
  answer?.(leave)
  answer = undefined
  leaving.value = false
}
watch(leaving, (isOpen) => !isOpen && reply(false))
const onUnload = (event: BeforeUnloadEvent) => hasUnsaved() && event.preventDefault()
addEventListener('beforeunload', onUnload)
onBeforeUnmount(() => removeEventListener('beforeunload', onUnload))

// After moving to another page, start keyboards and screen readers at its
// heading. A dialog looks after the focus itself.
router.afterEach(async (to, from, failure) => {
  if (failure) return
  menuOpen.value = false
  if (!to.meta.dialog) below = to.meta.public ? '/' : to.fullPath
  if (to.meta.dialog || from.meta.dialog || from.matched.length === 0 || to.path === from.path) return
  await nextTick()
  requestAnimationFrame(() => {
    // A new message starts in its box.
    if (!document.activeElement?.closest('[data-writing]')) document.querySelector<HTMLElement>('main h1')?.focus({ preventScroll: true })
  })
})
</script>

<template>
  <div class="flex flex-col" :class="fills ? 'h-dvh' : 'min-h-dvh'">
    <!-- Not through the address, which may hold a password link's secret. -->
    <a href="#main" class="sr-only z-20 bg-bg font-bold text-accent focus:not-sr-only focus:absolute focus:p-3" @click.prevent="skip">{{ t('nav.skip') }}</a>
    <header class="flex min-h-14 items-center gap-2 max-[26rem]:gap-0 border-b-4 border-rule bg-black px-2 text-white sm:px-4">
      <IconButton v-if="signedIn" class="lg:hidden" icon="menu" :label="t('nav.open')" @click="menuOpen = true" />
      <RouterLink to="/" class="px-2 text-xl leading-11 font-bold tracking-wide max-[26rem]:px-0 max-[26rem]:text-sm max-[26rem]:tracking-normal" :class="{ 'max-[22.5rem]:hidden': signedIn }" dir="ltr" translate="no">WHISPER<span class="text-brand">WELL</span></RouterLink>
      <div class="ms-auto flex items-center gap-1 max-[26rem]:gap-0">
        <IconButton v-if="signedIn" icon="search" :label="t('search.title')" aria-keyshortcuts="/" @click="openSearch" />
        <ChoiceMenu v-model="theme.theme" icon="theme" :label="t('theme.label')" :options="themeOptions" />
        <ChoiceMenu v-model="language" icon="globe" :label="t('language.label')" :options="languageOptions" />
        <ChoiceMenu v-if="signedIn" icon="account" :label="t('account.title')" :text="session.user?.displayName" :options="accountOptions" @choose="useAccount" />
      </div>
    </header>
    <p aria-live="polite" class="sr-only">{{ announcement }}</p>
    <p v-if="locale.failed" role="alert" class="p-4 font-bold text-accent">{{ t('language.failed') }}</p>
    <p v-if="signOutFailed" role="alert" class="p-4 font-bold text-accent">{{ t('error.connection') }}</p>
    <div class="flex grow" :class="{ 'min-h-0': fills }">
      <nav v-if="signedIn" :aria-label="t('nav.label')" class="hidden w-60 shrink-0 border-e-4 border-rule py-4 lg:block" :class="{ 'overflow-y-auto': fills }"><AppSidebar @switch="openSwitch" @write="openNew" /></nav>
      <main id="main" tabindex="-1" class="min-w-0 grow outline-none" :class="fills ? 'flex flex-col' : 'px-4 py-6 sm:px-8'">
        <EmptyState v-if="session.status === 'failed' && !route.meta.public" :title="t('error.title')" :text="t('error.text')"><AppButton @click="reload">{{ t('error.retry') }}</AppButton></EmptyState>
        <RouterView v-else />
      </main>
    </div>
    <AppDialog v-model:open="menuOpen" side :title="t('nav.label')">
      <nav :aria-label="t('nav.label')" class="-mx-4"><AppSidebar @switch="openSwitch" @write="openNew" /></nav>
    </AppDialog>
    <template v-if="signedIn">
      <SwitchDialog v-model:open="switching" />
      <ShortcutsDialog v-model:open="helping" />
      <StatusDialog v-if="said" v-model:open="saying" />
      <PictureDialog v-if="pictured" />
      <PersonCard v-if="asked" />
      <FormDialog v-if="formed" />
      <NewMessageDialog v-model:open="writingNew" />
      <AccountDialog v-if="route.meta.dialog === 'account'" @close="closeDialog" />
      <ChannelsDialog v-if="route.meta.dialog === 'channels'" @close="closeDialog" />
      <AdminDialog v-if="route.meta.dialog === 'administration'" @close="closeDialog" />
    </template>
    <AppDialog v-model:open="leaving" :title="t('dialog.discardQuestion')">
      <p>{{ t('dialog.leaveText') }}</p>
      <template #footer>
        <AppButton @click="reply(false)">{{ t('dialog.keepEditing') }}</AppButton>
        <AppButton variant="danger" @click="reply(true)">{{ t('dialog.discard') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
