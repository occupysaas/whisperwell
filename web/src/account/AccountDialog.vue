<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import BotsPanel from '../bots/BotsPanel.vue'
import { mayMake } from '../bots/bots'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import AppDialog from '../ui/AppDialog.vue'
import TabPanel from '../ui/TabPanel.vue'
import ApiTokens from './ApiTokens.vue'
import ChangePassword from './ChangePassword.vue'
import OidcLinks from './OidcLinks.vue'
import { shownPerson } from '../people/profile'
import AppButton from '../ui/AppButton.vue'
import OwnPicture from './OwnPicture.vue'
import NotificationsPanel from '../notifications/NotificationsPanel.vue'
import PreferencesPanel from './PreferencesPanel.vue'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const session = useSessionStore()
const live = useLiveStore()
const route = useRoute()
const router = useRouter()
const tab = ref('')
const tabs = computed(() => [{ key: 'signIn', label: t('signIn.title') }, { key: 'preferences', label: t('preferences.title') }, { key: 'notifications', label: t('notifications.title') }, { key: 'tokens', label: t('tokens.title') }, ...(live.ownBots.size || mayMake(live).length ? [{ key: 'bots', label: t('bots.title') }] : [])])
const linkProblem = ref('')
const passwords = ref<boolean>()
onMounted(async () => {
  // Linking a provider that didn't work ends here.
  const { error, ...query } = route.query
  if (error !== undefined) {
    linkProblem.value = error === 'oidc-taken' ? 'oidc.taken' : 'oidc.linkFailed'
    void router.replace({ query, hash: route.hash })
  }
  try {
    passwords.value = (await api.GET('/whisperwell/1/oidc')).data?.passwords ?? true
  } catch {
    passwords.value = true
  }
})
</script>

<template>
  <AppDialog v-model:tab="tab" :open="true" large :title="t('account.title')" :tabs="tabs" @update:open="emit('close')">
    <TabPanel tab="signIn">
      <div role="alert"><p v-if="linkProblem" class="mb-4 font-bold text-accent">{{ t(linkProblem) }}</p></div>
      <div class="grid max-w-3xl gap-8">
        <div v-if="session.user" class="min-w-0 wrap-anywhere">
          <p class="text-lg font-bold"><bdi>{{ session.user.displayName }}</bdi></p>
          <p class="text-muted"><bdi>{{ session.user.emailAddress }}</bdi></p>
        </div>
        <OwnPicture v-if="session.user" :name="session.user.displayName" />
        <div v-if="session.user"><AppButton aria-haspopup="dialog" @click="shownPerson = session.user.userId">{{ t('profile.show') }}</AppButton></div>
        <OidcLinks :passwords />
        <ChangePassword v-if="passwords" />
      </div>
    </TabPanel>
    <TabPanel tab="preferences"><PreferencesPanel /></TabPanel>
    <TabPanel tab="notifications"><NotificationsPanel /></TabPanel>
    <TabPanel tab="tokens"><ApiTokens :passwords class="max-w-3xl" /></TabPanel>
    <TabPanel tab="bots"><BotsPanel v-if="live.ownBots.size || mayMake(live).length" /></TabPanel>
  </AppDialog>
</template>
