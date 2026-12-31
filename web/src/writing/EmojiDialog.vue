<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppDialog from '../ui/AppDialog.vue'
import PickList from '../ui/PickList.vue'
import { findEmoji, rememberEmoji, useEmoji, type Emoji } from './emoji'

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ pick: [emoji: Emoji] }>()
const { t } = useI18n()
const live = useLiveStore()
const { all, load } = useEmoji()
const text = ref('')
watch(open, (now) => {
  text.value = ''
  if (now) void load(live.limits.emoji)
}, { immediate: true })
const found = computed(() => findEmoji(all.value, text.value, 40).map((e) => ({ key: e.name, name: `${e.character} ${e.name.replaceAll('_', ' ')}`.trim(), picture: e.picture })))
function pick({ key }: { key: string }) {
  rememberEmoji(key)
  open.value = false
  emit('pick', all.value.find((e) => e.name === key)!)
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t('compose.emoji')">
    <PickList v-model="text" :label="t('groups.find')" :options="found" :none="t('picker.none')" @pick="pick" />
  </AppDialog>
</template>
