<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import KeepMessages from './KeepMessages.vue'
import { limitName, limitsWith } from './limits'

// The rules for changing and deleting messages. Each change is saved at once.
const { t, locale } = useI18n()
const live = useLiveStore()
const session = useSessionStore()
const failed = ref(false)
const edit = 'message_content_edit_limit_seconds'
const within = 'move_messages_within_stream_limit_seconds'
const between = 'move_messages_between_streams_limit_seconds'
const remove = 'message_content_delete_limit_seconds'
const history = 'message_edit_history_visibility_policy'
const limits = (name: string) => [...limitsWith(live.realm[name]).map((s) => ({ value: String(s), label: limitName(s, locale.value) })), { value: '', label: t('messageSettings.noLimit') }]
const versions = computed(() => [{ value: 'all', label: t('messageSettings.versionsAll') }, { value: 'moves', label: t('messageSettings.versionsMoves') }, { value: 'none', label: t('messageSettings.versionsNone') }])
const chosen = (name: string) => String(live.realm[name] ?? '')

async function save(name: string, value: boolean | number | string | null) {
  failed.value = false
  failed.value = !await live.saveRealm(name, value)
}
const saveLimit = (name: string, value: string) => save(name, value ? Number(value) : null)
</script>

<template>
  <LoadingSpinner v-if="!live.ready" />
  <div v-else class="grid max-w-xl gap-2">
    <CheckBox :model-value="live.realm.allow_message_editing === true" :label="t('messageSettings.edit')" @update:model-value="save('allow_message_editing', $event)" />
    <FormField v-if="live.realm.allow_message_editing" :label="t('messageSettings.editLimit')">
      <SelectInput :model-value="chosen(edit)" :options="limits(edit)" @update:model-value="saveLimit(edit, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.within')">
      <SelectInput :model-value="chosen(within)" :options="limits(within)" @update:model-value="saveLimit(within, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.between')">
      <SelectInput :model-value="chosen(between)" :options="limits(between)" @update:model-value="saveLimit(between, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.deleteLimit')" :hint="t('messageSettings.deleteHint')">
      <SelectInput :model-value="chosen(remove)" :options="limits(remove)" @update:model-value="saveLimit(remove, $event)" />
    </FormField>
    <FormField :label="t('messageSettings.versions')">
      <SelectInput :model-value="chosen(history)" :options="versions" @update:model-value="save(history, $event)" />
    </FormField>
    <CheckBox :model-value="live.realm.inline_url_embed_preview === true" :label="t('messageSettings.links')" :hint="t('messageSettings.linksHint')" @update:model-value="save('inline_url_embed_preview', $event)" />
    <CheckBox v-if="session.email" :model-value="live.realm.message_content_allowed_in_email_notifications === true" :label="t('messageSettings.emailText')" @update:model-value="save('message_content_allowed_in_email_notifications', $event)" />
    <KeepMessages :value="Number(live.realm.message_retention_days ?? -1)" />
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
  </div>
</template>
