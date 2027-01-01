<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { useLiveStore } from '../live/live'
import { kindName, type ProfileField } from '../people/profile'
import AppButton from '../ui/AppButton.vue'
import { catchFocus } from '../app/focus'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import FieldForm from './FieldForm.vue'

// What administrators ask people to say about themselves.
const { t } = useI18n()
const live = useLiveStore()
const fields = ref<ProfileField[]>()
const failed = ref(false)
const problem = ref(false)
const busy = ref(false)
const editor = useTemplateRef('editor')
const add = useTemplateRef<HTMLElement>('add')
const doomed = ref<ProfileField>()
let latest = 0
async function load() {
  const mine = ++latest
  failed.value = false
  try {
    const { custom_fields: all } = await zulip('get', '/realm/profile_fields', {})
    if (mine === latest) fields.value = all as unknown as ProfileField[]
  } catch {
    if (mine === latest) failed.value = true
  }
}
void load()
live.listen({ event: (event) => { if (event.type === 'custom_profile_fields') { latest++; fields.value = event.fields as ProfileField[] } }, restarted: () => void load() })

async function move(field: ProfileField, by: -1 | 1, event: Event) {
  if (busy.value || !fields.value) return
  const button = event.currentTarget as HTMLButtonElement
  const order = fields.value.map((f) => f.id)
  const at = order.indexOf(field.id)
  order.splice(at, 1)
  order.splice(at + by, 0, field.id)
  if (await change(() => zulip('patch', '/realm/profile_fields', { values: { order } }))) {
    await nextTick()
    // At the end of the list only the other button still works.
    const both = [...button.parentElement?.querySelectorAll('button') ?? []].filter((b) => !b.disabled)
    ;(button.disabled ? both.find((b) => b.dataset.move) : button)?.focus()
  }
}
async function remove() {
  const field = doomed.value
  if (!field || !(await change(() => zulip('delete', '/realm/profile_fields/{field_id}', { path: { field_id: field.id } })))) return
  doomed.value = undefined
}
/** After a deletion, the button that opened the dialog is gone, and the focus is still in the closed dialog or nowhere. */
function closed() {
  const now = document.activeElement
  if (!now || now === document.body || !now.checkVisibility()) add.value?.querySelector('button')?.focus()
}
// A row can also go later, with an event, and take the focus with it.
watch(fields, () => {
  if (add.value?.parentElement?.contains(document.activeElement)) void catchFocus(() => add.value?.querySelector('button'))
})
async function change(work: () => Promise<unknown>) {
  if (busy.value) return false
  busy.value = true
  problem.value = false
  try {
    await work()
    await load()
  } catch {
    problem.value = true
  }
  busy.value = false
  return !problem.value
}
const about = computed(() => (f: ProfileField) => [t(kindName(f.type)), f.required && t('fields.required'), !f.editable_by_user && t('profile.closed')].filter(Boolean).join(' · '))
</script>

<template>
  <div class="max-w-3xl">
    <p>{{ t('fields.about') }}</p>
    <div ref="add" class="my-4"><AppButton variant="primary" @click="editor?.begin()">{{ t('fields.add') }}</AppButton></div>
    <div role="alert"><p v-if="problem && !doomed" class="mb-3 font-bold text-accent">{{ t('error.save') }}</p></div>
    <EmptyState v-if="failed && !fields" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!fields" />
    <EmptyState v-else-if="!fields.length" :title="t('fields.empty')" />
    <ul v-else>
      <li v-for="(f, i) in fields" :key="f.id" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
        <div class="min-w-0 grow basis-64">
          <p class="font-bold"><bdi :id="`profile-field-${f.id}`">{{ f.name }}</bdi></p>
          <p class="text-muted">{{ about(f) }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <AppButton data-move :disabled="i === 0" :aria-describedby="`profile-field-${f.id}`" @click="move(f, -1, $event)">{{ t('fields.up') }}</AppButton>
          <AppButton data-move :disabled="i === fields.length - 1" :aria-describedby="`profile-field-${f.id}`" @click="move(f, 1, $event)">{{ t('fields.down') }}</AppButton>
          <AppButton :aria-describedby="`profile-field-${f.id}`" @click="editor?.begin(f)">{{ t('fields.edit') }}</AppButton>
          <AppButton :aria-describedby="`profile-field-${f.id}`" @click="problem = false; doomed = f">{{ t('action.delete') }}</AppButton>
        </div>
      </li>
    </ul>
    <FieldForm ref="editor" @saved="load" />
    <AppDialog :open="!!doomed" :title="t('action.delete')" @close="closed" @update:open="doomed = undefined">
      <p class="wrap-anywhere"><bdi class="font-bold">{{ doomed?.name }}</bdi></p>
      <p class="mt-3">{{ t('fields.deleteText') }}</p>
      <p role="alert" class="mt-3 font-bold text-accent">{{ problem ? t('error.save') : '' }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :busy="busy" @click="remove">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
