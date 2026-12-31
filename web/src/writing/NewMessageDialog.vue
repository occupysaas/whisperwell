<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useLiveStore } from '../live/live'
import type { View } from '../messages/addresses'
import { byName } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import { matches } from '../people/groups'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import ComboInput from '../ui/ComboInput.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import TabPanel from '../ui/TabPanel.vue'
import { placeOf } from './drafts'
import { useWritingStore } from './writing'

// Chooses where to write, and goes there.
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const router = useRouter()
const live = useLiveStore()
const writing = useWritingStore()
const { address, peopleName, topicName, topicMeant } = useNames()
const tab = ref('channel')
const tabs = computed(() => [{ key: 'channel', label: t('switch.channel') }, { key: 'people', label: t('people.title') }])
const channel = ref('')
const topic = ref('')
const people = ref<number[]>([])
watch(open, () => {
  tab.value = 'channel'
  channel.value = topic.value = ''
  people.value = []
})
const channels = computed(() => [...live.channels.values()].filter((c) => c.subscribed && !c.archived).sort(byName).map((c) => ({ value: String(c.id), label: c.name })))
watch(channel, (id) => id && live.loadTopics(Number(id)).catch(() => {}))
const topics = computed(() => [...live.topics.get(Number(channel.value))?.values() ?? []].sort((a, b) => b.last - a.last).map((one) => topicName(one.name)))
const search = computed(() => {
  const all = [...live.active].filter((id) => !people.value.includes(id)).map((id) => ({ value: String(id), label: live.people.get(id) || String(id) }))
  return (text: string) => {
    const found = all.filter((p) => matches(p.label, text))
    return Promise.resolve({ options: found.slice(0, 25), more: found.length > 25 })
  }
})
const view = computed((): View | undefined => {
  if (tab.value === 'people') return people.value.length ? { kind: 'direct', people: [...people.value].sort((a, b) => a - b) } : undefined
  return channel.value ? { kind: 'channel', channel: Number(channel.value), ...(topic.value.trim() && { topic: topicMeant(topic.value) }) } : undefined
})
async function start() {
  if (!view.value) return
  const to = view.value
  open.value = false
  writing.focus = placeOf(to, live.me)
  await router.push(address(to))
}
</script>

<template>
  <AppDialog v-model:open="open" v-model:tab="tab" :title="t('compose.new')" :tabs="tabs">
    <form id="new-message" @submit.prevent="start"><TabPanel tab="channel" class="grid gap-4">
      <FormField :label="t('switch.channel')"><SearchInput v-model="channel" :options="channels" /></FormField>
      <FormField :label="t('compose.topic')"><ComboInput v-model="topic" :options="topics" :most="60" /></FormField>
    </TabPanel>
    <TabPanel tab="people" class="grid gap-4">
      <FormField :label="t('field.person')"><SearchInput :key="people.length" people :search="search" @choose="people.push(Number($event.value))" /></FormField>
      <ul class="flex flex-wrap gap-2">
        <li v-for="(id, i) in people" :key="id"><AppButton @click="people.splice(i, 1)">{{ t('groups.remove') }} <bdi>{{ peopleName([id]) }}</bdi></AppButton></li>
      </ul>
    </TabPanel></form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" type="submit" form="new-message" :disabled="!view">{{ t('compose.start') }}</AppButton>
    </template>
  </AppDialog>
</template>
