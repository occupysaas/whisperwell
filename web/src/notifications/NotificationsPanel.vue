<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import CheckBox from '../ui/CheckBox.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { askPermission, permission, readPermission, ring, show } from './browser'
import { settingNames, type Way } from './rules'

// Each change is saved at once.
const { t } = useI18n()
const live = useLiveStore()
const failed = ref(false)
onMounted(() => {
  readPermission()
  addEventListener('focus', readPermission) // it can change in the browser's settings
})
onBeforeUnmount(() => removeEventListener('focus', readPermission))

const states = { granted: 'notifications.allowed', default: 'notifications.offer', denied: 'notifications.blocked', none: 'notifications.cannot' }
const kinds = [['direct', 'notifications.direct'], ['followed', 'notifications.followed'], ['all', 'notifications.all']] as const
const ways = [['screen', 'notifications.screen'], ['sound', 'notifications.sound']] as const
const switches = computed(() => [
  ['wildcard_mentions_notify', t('notifications.wildcard')],
  ['enable_followed_topic_wildcard_mentions_notify', t('notifications.wildcardFollowed')],
  ['pm_content_in_desktop_notifications', t('notifications.content')],
] as const)
const silent = computed(() => live.settings.notification_sound === 'none')
const isOn = (way: Way, kind: keyof typeof settingNames.screen) => live.settings[settingNames[way][kind]] === true && !(way === 'sound' && silent.value)

async function save(name: string, value: unknown) {
  failed.value = false
  if (!await live.saveSetting(name, value)) failed.value = true
}
async function choose(way: Way, kind: keyof typeof settingNames.screen, value: boolean) {
  if (way === 'sound' && value && silent.value) {
    // Another program turned all sounds off. Only this one comes back.
    for (const [other] of kinds) if (other !== kind && live.settings[settingNames.sound[other]] === true) await save(settingNames.sound[other], false)
    await save('notification_sound', 'zulip')
  }
  await save(settingNames[way][kind], value)
}
function test() {
  show('Whisperwell', { body: t('notifications.test'), tag: 'test', icon: '/icon.svg' }, () => {})
  void ring()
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
          <th v-for="[way, label] in ways" :id="`way-${way}`" :key="way" scope="col" class="w-20 px-1 py-2 text-center text-sm">{{ t(label) }}</th>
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
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
  </div>
</template>
