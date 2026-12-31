<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { useLiveStore } from '../live/live'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import { limitName, limitsWith } from './limits'

// The rules for changing and deleting messages. Each change is saved at once.
const { t, locale } = useI18n()
const live = useLiveStore()
const failed = ref(false)
const refused = ref(0)
const edit = 'message_content_edit_limit_seconds'
const remove = 'message_content_delete_limit_seconds'
const history = 'message_edit_history_visibility_policy'
const limits = (name: string) => [...limitsWith(live.realm[name]).map((s) => ({ value: String(s), label: limitName(s, locale.value) })), { value: '', label: t('messageSettings.noLimit') }]
const versions = computed(() => [{ value: 'all', label: t('messageSettings.versionsAll') }, { value: 'moves', label: t('messageSettings.versionsMoves') }, { value: 'none', label: t('messageSettings.versionsNone') }])
const chosen = (name: string) => String(live.realm[name] ?? '')

async function save(name: string, value: boolean | number | string | null) {
  failed.value = false
  const { realm } = live
  const before = realm[name]
  realm[name] = value
  try {
    await zulip('patch', '/realm', { values: { [name]: value } as object })
  } catch {
    if (live.realm[name] === value) live.realm[name] = before
    failed.value = true
    refused.value++
  }
}
const saveLimit = (name: string, value: string) => save(name, value ? Number(value) : null)
</script>

<template>
  <LoadingSpinner v-if="!live.ready" />
  <div v-else :key="refused" class="grid max-w-xl gap-2">
    <CheckBox :model-value="live.realm.allow_message_editing === true" :label="t('messageSettings.edit')" @update:model-value="save('allow_message_editing', $event)" />
    <FormField v-if="live.realm.allow_message_editing" :label="t('messageSettings.editLimit')">
      <SelectInput :model-value="chosen(edit)" :options="limits(edit)" @update:model-value="saveLimit(edit, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.deleteLimit')" :hint="t('messageSettings.deleteHint')">
      <SelectInput :model-value="chosen(remove)" :options="limits(remove)" @update:model-value="saveLimit(remove, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.versions')">
      <SelectInput :model-value="chosen(history)" :options="versions" @update:model-value="save(history, $event)" />
    </FormField>
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
  </div>
</template>
