<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import { useWritingStore, type Sending } from './writing'

// A message that the server hasn't confirmed.
defineProps<{ one: Sending }>()
const { t } = useI18n()
const writing = useWritingStore()
const texts = { sending: 'compose.sending', checking: 'compose.checking', unsure: 'compose.unsure' } as const
</script>

<template>
  <div data-sending class="px-4 pt-3 ps-17 sm:px-6 sm:ps-19">
    <p dir="auto" class="whitespace-pre-wrap text-muted wrap-anywhere">{{ one.text }}</p>
    <p role="status" class="text-sm" :class="one.state === 'unsure' ? 'font-bold text-accent' : 'text-muted'">{{ t(texts[one.state]) }}</p>
    <div v-if="one.state === 'unsure'" class="mt-2 flex flex-wrap gap-2">
      <AppButton @click="writing.again(one)">{{ t('compose.again') }}</AppButton>
      <AppButton @click="writing.takeBack(one)">{{ t('compose.edit') }}</AppButton>
    </div>
  </div>
</template>
