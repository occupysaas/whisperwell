<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import VoteButton from '../ui/VoteButton.vue'
import type { Message } from './message'
import { nextNumber, type Poll } from './poll'
import PollDialog from './PollDialog.vue'

// A poll in a message. Everyone who reads it can vote, for several options too, and add one.
const props = defineProps<{ message: Message; poll: Poll; open: boolean }>()
const emit = defineEmits<{ changed: [] }>()
const { t, locale } = useI18n()
const live = useLiveStore()
const all = computed(() => new Set(props.poll.options.flatMap((o) => o.voters)).size)
const options = computed(() => props.poll.options.map((o) => {
  const { length } = o.voters
  // A screen reader reads the title too, so not a very long one.
  const names = length && length <= 20 ? new Intl.ListFormat(locale.value).format(o.voters.map((id) => live.people.get(id) || t('messages.unknown'))) : ''
  return { ...o, names, mine: o.voters.includes(live.me), share: all.value ? (length / all.value) * 100 : 0 }
}))

async function change(data: Record<string, unknown>) {
  try {
    await zulip('post', '/submessage', { values: { message_id: props.message.id, msg_type: 'widget', content: JSON.stringify(data) } })
    emit('changed')
  } catch (error) {
    return error instanceof ZulipError && error.status < 500 && error.status !== 401 ? t('poll.refused') : t('error.connection')
  }
}
// The event shows the vote, here and for everyone else.
const problem = ref<string>()
const underWay = new Set<string>()
async function vote(key: string, mine: boolean) {
  if (underWay.has(key)) return
  underWay.add(key)
  problem.value = await change({ type: 'vote', key, vote: mine ? -1 : 1 })
  underWay.delete(key)
}
const asking = ref(false)
const kind = ref<'option' | 'question'>('option')
function ask(what: 'option' | 'question') {
  kind.value = what
  asking.value = true
}
const save = (text: string) => change(kind.value === 'option' ? { type: 'new_option', idx: nextNumber(props.message, live.me), option: text } : { type: 'question', question: text })
</script>

<template>
  <div class="max-w-xl">
    <p class="font-bold wrap-anywhere" dir="auto">{{ poll.question || t('poll.title') }}</p>
    <ul v-if="options.length" class="mt-2 grid gap-1.5">
      <li v-for="o in options" :key="o.key">
        <VoteButton :text="o.text" :count="o.voters.length" :names="o.names" :few="o.voters.length <= 3" :share="o.share" :on="o.mine" :disabled="!open" @click="vote(o.key, o.mine)" />
      </li>
    </ul>
    <p v-if="problem" role="alert" class="mt-2 font-bold text-accent">{{ problem }}</p>
    <div v-if="open" class="mt-2 flex flex-wrap gap-2">
      <AppButton @click="ask('option')">{{ t('poll.addOption') }}</AppButton>
      <AppButton v-if="message.sender_id === live.me" @click="ask('question')">{{ t('poll.changeQuestion') }}</AppButton>
    </div>
    <PollDialog v-model:open="asking" :kind="kind" :question="poll.question" :taken="kind === 'option' ? poll.options.map((o) => o.text) : undefined" :save="save" />
  </div>
</template>
