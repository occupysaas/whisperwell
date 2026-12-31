<script setup lang="ts">
import { computed, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { useLiveStore } from '../live/live'
import type { Status, StatusEmoji } from '../live/statuses'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import TextInput from '../ui/TextInput.vue'
import { shown, type Emoji } from '../writing/emoji'
import EmojiDialog from '../writing/EmojiDialog.vue'

// Says what one is doing: a text, an emoji, or both.
const open = defineModel<boolean>('open', { required: true })
const longest = 60
const { t } = useI18n()
const live = useLiveStore()
const form = useId()
const text = ref('')
const emoji = ref<StatusEmoji>()
const picking = ref(false)
const busy = ref(false)
const chooser = useTemplateRef('chooser')
const problem = ref<string>()
// As it was when the dialog opened. Only what someone changed is sent.
const before = ref<Status>()
watch(open, () => {
  before.value = live.statuses.get(live.me)
  text.value = before.value?.text ?? ''
  emoji.value = before.value?.emoji
  problem.value = undefined
}, { immediate: true })
watch([text, emoji], () => (problem.value = undefined))
const look = computed(() => emoji.value && shown(emoji.value, live.ownEmoji))
const name = computed(() => emoji.value?.emoji_name.replaceAll('_', ' '))
const otherText = computed(() => text.value.trim() !== (before.value?.text ?? ''))
const otherEmoji = computed(() => emoji.value?.emoji_code !== before.value?.emoji?.emoji_code || emoji.value?.emoji_name !== before.value?.emoji?.emoji_name)
const dirty = computed(() => otherText.value || otherEmoji.value)
function pick(one: Emoji) {
  emoji.value = { emoji_name: one.name, emoji_code: one.code, reaction_type: one.picture ? 'realm_emoji' : 'unicode_emoji' }
}
function noEmoji() {
  emoji.value = undefined
  chooser.value?.querySelector('button')?.focus() // the button that was pressed goes away
}
function save() {
  if (!dirty.value) return void (open.value = false)
  return send({ ...otherText.value && { status_text: text.value.trim() }, ...otherEmoji.value && (emoji.value ?? { emoji_name: '' }) })
}
async function send(values: { status_text?: string } & Partial<StatusEmoji>) {
  if (busy.value) return
  const over = [...values.status_text ?? ''].length - longest
  if (over > 0) return void (problem.value = t('compose.tooLong', { n: over }))
  busy.value = true
  try {
    await zulip('post', '/users/me/status', { values })
    open.value = false
  } catch {
    problem.value = t('error.save')
  }
  busy.value = false
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t('status.set')" :dirty="dirty">
    <form :id="form" class="grid" @submit.prevent="save">
      <FormField :label="t('status.text')" :hint="t('status.hint')" :error="problem"><TextInput v-model="text" autocomplete="off" /></FormField>
    </form>
    <div ref="chooser" class="mt-4 flex flex-wrap items-center gap-2">
      <AppButton @click="picking = true">
        <img v-if="look && look.picture" :src="look.picture" alt="" class="size-5 object-contain">
        <span v-else-if="look && look.character" aria-hidden="true">{{ look.character }}</span>
        {{ name ?? t('status.choose') }}
      </AppButton>
      <AppButton v-if="emoji" @click="noEmoji">{{ t('status.noEmoji') }}</AppButton>
    </div>
    <EmojiDialog v-model:open="picking" @pick="pick" />
    <template #footer="{ close }">
      <AppButton v-if="before" :disabled="busy" @click="send({ status_text: '', emoji_name: '' })">{{ t('status.clear') }}</AppButton>
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" type="submit" :form="form" :busy="busy">{{ t('action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
