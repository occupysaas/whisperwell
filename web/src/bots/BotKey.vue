<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { kinds, tools, webhookAddress, type Bot, type Secrets } from './bots'

// What a program needs to use a bot: the new key, or for a webhook an address with it. The
// server doesn't show it again.
const props = defineProps<{ bot: Bot; secrets: Secrets }>()
const { t, locale } = useI18n()
const live = useLiveStore()
const origin = String(live.realm.url ?? location.origin)
const tool = ref<string>(tools[0].value)
const channel = ref('')
const topic = ref('')
const channels = computed(() => [
  { value: '', label: props.bot.bot_owner_id === live.me ? t('bots.toMe') : t('bots.toOwner') },
  ...[...live.channels.values()].filter((c) => c.subscribed && !c.archived && (!c.private || props.bot.bot_owner_id === live.me)).sort((a, b) => a.name.localeCompare(b.name, locale.value)).map((c) => ({ value: String(c.id), label: c.name })),
])
// Someone can leave the channel elsewhere, or archive it.
watch(channels, (all) => { if (!all.some((c) => c.value === channel.value)) channel.value = '' })
const address = computed(() => webhookAddress(origin, tool.value, props.secrets.api_key, channel.value, topic.value))
const shown = computed(() => [
  { value: props.secrets.token, label: 'bots.token', hint: 'bots.tokenHint' },
  { value: props.secrets.signing_secret, label: 'bots.secret', hint: 'bots.secretHint' },
  { value: origin, label: 'bots.server' },
  { value: props.bot.email, label: 'signIn.email' },
  { value: props.secrets.api_key, label: 'bots.key', hint: 'tokens.newHint' },
].filter((one) => one.value !== undefined) as { value: string; label: string; hint?: string }[])
const canCopy = !!navigator.clipboard // only on HTTPS and on this computer
const copied = ref('')
/** Names what was copied, so that a screen reader says it for the next one too. */
const said = computed(() => {
  if (props.bot.bot_type === kinds.webhook) return copied.value && copied.value === address.value ? t('tokens.copied') : ''
  const one = shown.value.find((s) => s.value === copied.value)
  return one ? `${t('tokens.copied')}: ${t(one.label)}` : ''
})
async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = text
  } catch {
    // Not allowed. The text can still be selected.
  }
}
</script>

<template>
  <div class="grid gap-4">
    <template v-if="bot.bot_type === kinds.webhook">
      <FormField :label="t('bots.tool')"><SelectInput v-model="tool" :options="tools.map((o) => ({ value: o.value, label: o.value === 'github' ? o.label : t(o.label) }))" /></FormField>
      <FormField :label="t('bots.where')"><SelectInput v-model="channel" :options="channels" /></FormField>
      <FormField v-if="channel" :label="t('compose.topic')" :hint="t('bots.topicHint')"><TextInput v-model="topic" autocomplete="off" maxlength="60" /></FormField>
      <FormRow>
        <FormField :label="t('bots.address')" :hint="t('bots.addressHint')"><TextInput :model-value="address" readonly dir="ltr" /></FormField>
        <FormActions v-if="canCopy"><AppButton @click="copy(address)">{{ copied === address ? t('tokens.copied') : t('tokens.copy') }}</AppButton></FormActions>
      </FormRow>
    </template>
    <template v-else>
      <template v-for="one in shown" :key="one.label">
        <FormField v-if="!one.hint" :label="t(one.label)"><TextInput :model-value="one.value" readonly dir="ltr" /></FormField>
        <FormRow v-else>
          <FormField :label="t(one.label)" :hint="t(one.hint)"><TextInput data-key :model-value="one.value" readonly dir="ltr" /></FormField>
          <FormActions v-if="canCopy"><AppButton :aria-label="`${copied === one.value ? t('tokens.copied') : t('tokens.copy')}: ${t(one.label)}`" @click="copy(one.value)">{{ copied === one.value ? t('tokens.copied') : t('tokens.copy') }}</AppButton></FormActions>
        </FormRow>
      </template>
    </template>
    <p role="status" class="sr-only">{{ said }}</p>
  </div>
</template>
