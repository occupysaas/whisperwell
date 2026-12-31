<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { limitName, limitsWith } from '../admin/limits'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import AlertWords from './AlertWords.vue'
import { askPermission, permission, readPermission, ring, show } from './browser'
import { settingNames } from './rules'

// Each change is saved at once.
const { t, locale } = useI18n()
const live = useLiveStore()
const session = useSessionStore()
const failed = ref(false)
onMounted(() => {
  readPermission()
  addEventListener('focus', readPermission) // it can change in the browser's settings
})
onBeforeUnmount(() => removeEventListener('focus', readPermission))

const states = { granted: 'notifications.allowed', default: 'notifications.offer', denied: 'notifications.blocked', none: 'notifications.cannot' }
const kinds = [['direct', 'notifications.direct'], ['followed', 'notifications.followed'], ['all', 'notifications.all']] as const
type Way = keyof typeof settingNames
/** Email only on a server that can send any. */
const ways = computed<[Way, string][]>(() => [['screen', 'notifications.screen'], ['sound', 'notifications.sound'], ...(session.email ? [['email', 'notifications.email'] as [Way, string]] : [])])
const period = 'email_notifications_batching_period_seconds'
const periods = computed(() => limitsWith(live.settings[period]).map((s) => ({ value: String(s), label: limitName(s, locale.value) })))
const switches = computed<(readonly [string, string])[]>(() => [
  ['wildcard_mentions_notify', t('notifications.wildcard')],
  ['enable_followed_topic_wildcard_mentions_notify', t('notifications.wildcardFollowed')],
  ['pm_content_in_desktop_notifications', t('notifications.content')],
  ...(session.email && live.realm.message_content_allowed_in_email_notifications !== false ? [['message_content_in_email_notifications', t('notifications.emailText')] as const] : []),
])
const silent = computed(() => live.settings.notification_sound === 'none')
const isOn = (way: Way, kind: keyof typeof settingNames.screen) => live.settings[settingNames[way][kind]] === true && !(way === 'sound' && silent.value)

async function save(name: string, value: unknown) {
  failed.value = false
  if (!await live.saveSetting(name, value)) failed.value = true
}
async function choose(way: Way, kind: keyof typeof settingNames.screen, value: boolean) {
  if (way === 'sound' && value && silent.value) {
    // Another program turned all sounds off. The others come back as they were.
    await save('notification_sound', 'zulip')
    if (failed.value) return
  }
  await save(settingNames[way][kind], value)
}
function test() {
  show('Whisperwell', { body: t('notifications.test'), tag: 'test', icon: '/icon.svg' }, () => {})
  if (kinds.some(([kind]) => isOn('sound', kind))) void ring()
}
</script>

<template>
  <LoadingSpinner v-if="!live.ready" />
  <div v-else class="grid max-w-xl gap-4">
    <div class="grid justify-items-start gap-2">
      <p role="status">{{ t(states[permission]) }}</p>
      <AppButton v-if="permission === 'default'" variant="primary" @click="askPermission">{{ t('notifications.turnOn') }}</AppButton>
      <AppButton v-if="permission === 'granted'" @click="test">{{ t('notifications.try') }}</AppButton>
    </div>
    <table class="w-full text-start">
      <thead>
        <tr class="border-b border-hair">
          <th scope="col" class="py-2 pe-2 text-start">{{ t('notifications.what') }}</th>
          <th v-for="[way, label] in ways" :id="`way-${way}`" :key="way" scope="col" class="w-20 px-1 max-[26rem]:w-16 py-2 text-center text-sm">{{ t(label) }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="[kind, label] in kinds" :key="kind" class="border-b border-hair">
          <th :id="`kind-${kind}`" scope="row" class="py-2 pe-2 text-start font-normal wrap-anywhere">{{ t(label) }}</th>
          <td v-for="[way] in ways" :key="way" class="p-0">
            <CheckBox :named="`kind-${kind} way-${way}`" :model-value="isOn(way, kind)" @update:model-value="choose(way, kind, $event)" />
          </td>
        </tr>
      </tbody>
    </table>
    <div>
      <CheckBox v-for="[name, label] in switches" :key="name" :model-value="live.settings[name] === true" :label="label" @update:model-value="save(name, $event)" />
    </div>
    <FormField v-if="session.email" :label="t('notifications.wait')">
      <SelectInput :model-value="String(live.settings[period])" :options="periods" @update:model-value="save(period, Number($event))" />
    </FormField>
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
    <AlertWords />
  </div>
</template>
