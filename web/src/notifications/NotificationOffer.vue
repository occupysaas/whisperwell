<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import { askPermission, permission, readPermission } from './browser'

// Asks once in each browser. Your account has the same button later.
const { t } = useI18n()
const key = 'whisperwell.notifications.asked'
const asked = ref(localStorage.getItem(key) !== null)
onMounted(readPermission)
function done() {
  localStorage.setItem(key, '1')
  asked.value = true
}
async function turnOn() {
  await askPermission()
  done()
}
</script>

<template>
  <section v-if="!asked && permission === 'default'" :aria-label="t('notifications.title')" class="mb-4 flex flex-wrap items-center gap-2 border-4 border-rule p-3">
    <p class="min-w-0 grow basis-60">{{ t('notifications.offer') }}</p>
    <AppButton variant="primary" @click="turnOn">{{ t('notifications.turnOn') }}</AppButton>
    <AppButton @click="done">{{ t('notifications.notNow') }}</AppButton>
  </section>
</template>
