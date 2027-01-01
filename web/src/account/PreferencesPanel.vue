<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useShortcutStore } from '../app/shortcuts'
import { useLiveStore } from '../live/live'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'

// Each change is saved at once.
const { t } = useI18n()
const live = useLiveStore()
const keys = useShortcutStore()
const failed = ref('')
/** Zulip's numbers, from everyone to nobody. */
const readers = computed(() => [['1', 'groups.everyone'], ['2', 'groups.allMembers'], ['5', 'groups.moderators'], ['3', 'groups.administrators'], ['4', 'groups.nobody']]
  .map(([value, label]) => ({ value: value!, label: t(label!) })))
const switches = computed(() => [
  { name: 'enter_sends', label: t('compose.enterSends') },
  { name: 'enable_drafts_synchronization', label: t('preferences.drafts'), hint: t('preferences.draftsHint') },
  { name: 'twenty_four_hour_time', label: t('preferences.clock'), hint: t('preferences.clockHint') },
  live.realm.presence_disabled === true
    ? { name: 'presence_enabled', label: t('preferences.online'), hint: t('preferences.onlineOff'), disabled: true }
    : { name: 'presence_enabled', label: t('preferences.online') },
  // Two settings in one. It's on as long as others see any of it.
  { name: 'send_private_typing_notifications', also: 'send_stream_typing_notifications', label: t('preferences.typing') },
  { name: 'receives_typing_notifications', label: t('preferences.seesTyping') },
  { name: 'send_read_receipts', label: t('preferences.receipts') },
  { name: 'allow_private_data_export', label: t('preferences.export'), hint: t('preferences.exportHint') },
])
async function save(value: boolean | number, ...names: string[]) {
  failed.value = ''
  for (const name of names) if (!await live.saveSetting(name, value)) failed.value = name
}
</script>

<template>
  <LoadingSpinner v-if="!live.ready" />
  <div v-else class="grid max-w-xl gap-2">
    <div v-for="s in switches" :key="s.name">
      <CheckBox :model-value="(live.settings[s.name] === true || !!s.also && live.settings[s.also] === true) && !s.disabled" :label="s.label" :hint="s.hint" :disabled="s.disabled" @update:model-value="save($event, s.name, ...(s.also ? [s.also] : []))" />
    </div>
    <CheckBox v-model="keys.on" :label="t('keys.on')" :hint="t('keys.onHint')" />
    <FormField :label="t('preferences.email')">
      <SelectInput :model-value="String(live.settings.email_address_visibility)" :options="readers" @update:model-value="save(Number($event), 'email_address_visibility')" />
    </FormField>
    <p role="alert" class="font-bold text-accent">{{ failed && t('error.save') }}</p>
  </div>
</template>
