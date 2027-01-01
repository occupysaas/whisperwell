<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'

const props = defineProps<{ channel: number; topic: string; empty: boolean }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const deleting = ref(false)
const failed = ref(false)
// Empty: whatever comes under this name now is something new, so the question is over.
const emptied = ref(false)
watch(() => props.empty, (empty) => { if (empty) emptied.value = true })
watch(() => emptied.value && !deleting.value, (over) => { if (over) emit('close') })

async function remove() {
  if (deleting.value) return
  deleting.value = true
  failed.value = false
  try {
    // False if the server ran out of time. Then this asks again, because others may have
    // written something meanwhile.
    const { complete } = await zulip('post', '/streams/{stream_id}/delete_topic', { path: { stream_id: props.channel }, values: { topic_name: props.topic } })
    if (complete) emit('close')
  } catch {
    failed.value = true
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <AppDialog :open="true" :title="t('topic.deleteTitle')" @update:open="emit('close')">
    <p>{{ t('topic.deleteText') }}</p>
    <p v-if="failed" role="alert" class="mt-3 font-bold text-accent">{{ t('error.connection') }}</p>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="danger" :disabled="deleting" @click="remove">{{ t('action.delete') }}</AppButton>
    </template>
  </AppDialog>
</template>
