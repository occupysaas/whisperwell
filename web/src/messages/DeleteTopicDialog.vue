<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'

const props = defineProps<{ channel: number; topic: string }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const deleting = ref(false)
const failed = ref(false)

async function remove() {
  if (deleting.value) return
  deleting.value = true
  failed.value = false
  try {
    // A long topic takes several requests.
    let done = false
    while (!done) done = (await zulip('post', '/streams/{stream_id}/delete_topic', { path: { stream_id: props.channel }, values: { topic_name: props.topic } })).complete
    emit('close')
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
