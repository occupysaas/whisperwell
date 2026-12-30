<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useLiveStore } from '../live/live'
import type { View } from '../messages/addresses'
import AppDialog from '../ui/AppDialog.vue'
import PickList from '../ui/PickList.vue'
import { find } from './find'
import { useNames } from './names'

const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const router = useRouter()
const live = useLiveStore()
const { topicName, peopleName, address } = useNames()
const text = ref('')
watch(open, () => (text.value = ''))

function everything() {
  const one = (key: string, name: string, last: number, view: View, about?: string) => ({ key, name, last, view, about })
  const topics = [...live.topics].flatMap(([channel, known]) => [...known.values()].map((topic) =>
    one(`c${channel} ${topic.name}`, topicName(topic.name), topic.last, { kind: 'channel', channel, topic: topic.name }, live.channels.get(channel)?.name)))
  const last = (channel: number) => Math.max(0, ...[...live.topics.get(channel)?.values() ?? []].map((topic) => topic.last))
  const channels = [...live.channels.values()].map((c) => one(`c${c.id}`, c.name, last(c.id), { kind: 'channel', channel: c.id }, t('switch.channel')))
  const conversations = [...live.conversations.values()].map((c) => one(`d${c.people.join()}`, peopleName(c.people), c.last, { kind: 'direct', people: c.people }))
  const people = [...live.active].filter((id) => !live.conversations.has(String(id))).map((id) => one(`d${id}`, peopleName([id]), 0, { kind: 'direct', people: [id] }))
  return [...channels, ...topics, ...conversations, ...people]
}
// Only when the text changes. Otherwise a new message could move another conversation to
// where someone is about to press Enter.
const found = shallowRef<ReturnType<typeof everything>>([])
watch([open, text], () => (found.value = open.value ? find(everything(), text.value) : []), { immediate: true })

async function go({ view }: { view: View }) {
  open.value = false
  await router.push(address(view))
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t('switch.title')">
    <PickList v-model="text" :label="t('switch.label')" :options="found" :none="t('picker.none')" @pick="go" />
  </AppDialog>
</template>
