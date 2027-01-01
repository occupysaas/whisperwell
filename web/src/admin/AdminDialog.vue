<script setup lang="ts">
import { computed, h, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useSessionStore } from '../stores/session'
import { adminTabs } from '../router'
import AppDialog from '../ui/AppDialog.vue'
import TabPanel from '../ui/TabPanel.vue'
import BotsPanel from '../bots/BotsPanel.vue'
import EmailSettings from './EmailSettings.vue'
import ExportPanel from './ExportPanel.vue'
import FieldsPanel from './FieldsPanel.vue'
import GroupsPanel from './GroupsPanel.vue'
import HistoryPanel from './HistoryPanel.vue'
import InvitationsPanel from './InvitationsPanel.vue'
import MessageSettings from './MessageSettings.vue'
import PeoplePanel from './PeoplePanel.vue'
import PermissionsPanel from './PermissionsPanel.vue'
import SignInSettings from './SignInSettings.vue'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const names = { people: 'people.title', invitations: 'invitations.title', groups: 'groups.title', permissions: 'groups.permissions', profiles: 'fields.title', bots: 'bots.title', messages: 'messages.title', 'sign-in': 'signIn.settings', email: 'email.title', export: 'export.title', history: 'history.title' }
const panels = { people: PeoplePanel, invitations: InvitationsPanel, groups: GroupsPanel, permissions: PermissionsPanel, profiles: FieldsPanel, bots: () => h(BotsPanel, { all: true }), messages: MessageSettings, 'sign-in': SignInSettings, email: EmailSettings, export: ExportPanel, history: HistoryPanel }
const tabs = computed(() => adminTabs.map((key) => ({ key, label: t(names[key]) })))
// The open tab is in the address. The dialog empties it when it closes.
const tab = computed({
  get: () => String(route.params.tab || adminTabs[0]),
  set: (key) => { if (key) void router.replace('/administration/' + key) },
})
const session = useSessionStore()
watch(() => session.administrator, (is) => { if (!is) void router.replace('/') })
// A tab loads when it is first opened, and keeps what it has.
const seen = reactive(new Set<string>())
watch(tab, (key) => seen.add(key), { immediate: true })
</script>

<template>
  <AppDialog v-model:tab="tab" :open="true" large :title="t('admin.title')" :tabs="tabs" @update:open="emit('close')">
    <TabPanel v-for="key in adminTabs" :key="key" :tab="key"><component :is="panels[key]" v-if="seen.has(key)" /></TabPanel>
  </AppDialog>
</template>
