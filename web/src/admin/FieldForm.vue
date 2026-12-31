<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { focusError } from '../app/focus'
import { useLiveStore } from '../live/live'
import { choicesOf, isLink, kindName, kinds, siteOf, username, type ProfileField } from '../people/profile'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'

// Makes a profile field, or changes one. Its kind stays, because of what people wrote.
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const live = useLiveStore()
const blank = () => ({ name: '', kind: String(kinds.short), hint: '', site: 'custom', address: '', required: false, editable: true, choices: [{ key: '', text: '' }] })
const open = ref(false)
const field = ref<ProfileField>()
const form = ref(blank())
const before = ref('')
const wrong = ref<{ name?: string; choices?: string; address?: string }>({})
const failed = ref(false)
const busy = ref(false)
const list = useTemplateRef<HTMLElement>('list')
const dirty = computed(() => JSON.stringify(form.value) !== before.value)
const kind = computed(() => Number(form.value.kind))
/** One that the server knows has its own name and address. */
const known = computed(() => kind.value === kinds.account && form.value.site !== 'custom')

function begin(of?: ProfileField) {
  if (busy.value) return
  field.value = of
  form.value = blank()
  if (of) {
    const { subtype, url_pattern: address } = siteOf(of)
    Object.assign(form.value, { name: of.name, kind: String(of.type), hint: of.hint, required: of.required, editable: of.editable_by_user, site: subtype || 'custom', address })
    if (of.type === kinds.choice) form.value.choices = choicesOf(of).map((c) => ({ key: c.value, text: c.label }))
  }
  before.value = JSON.stringify(form.value)
  wrong.value = {}
  failed.value = false
  open.value = true
}
defineExpose({ begin })

async function addChoice() {
  form.value.choices.push({ key: '', text: '' })
  await nextTick()
  list.value?.querySelector<HTMLElement>('li:last-child input')?.focus()
}
async function dropChoice(i: number) {
  form.value.choices.splice(i, 1)
  await nextTick()
  list.value?.querySelector<HTMLElement>(`li:nth-child(${Math.min(i + 1, form.value.choices.length)}) input`)?.focus()
}
/** What people chose is saved by a key, so a choice keeps its own when its text changes, and a new one never gets the key of one that was removed. */
async function choiceData() {
  const before = field.value ? choicesOf(field.value) : []
  // Another administrator may have added some since. Without them, people's answers would be deleted.
  const { custom_fields: all } = field.value ? await zulip('get', '/realm/profile_fields', {}) : { custom_fields: [] }
  const now = (all as unknown as ProfileField[]).find((f) => f.id === field.value?.id)
  const added = (now ? choicesOf(now) : []).filter((c) => !before.some((b) => b.value === c.value))
  const used = [...before, ...added].map((c) => Number(c.value)).filter(Number.isInteger)
  let next = Math.max(-1, ...used) + 1
  return Object.fromEntries([...form.value.choices.filter((c) => c.text.trim()), ...added.map((c) => ({ key: c.value, text: c.label }))].map((c, i) => [c.key || String(next++), { text: c.text.trim(), order: String(i + 1) }]))
}

async function save() {
  if (busy.value) return
  const f = form.value
  failed.value = false
  wrong.value = {}
  if (!known.value && !f.name.trim()) wrong.value.name = t('fields.nameMissing')
  const texts = f.choices.map((c) => c.text.trim()).filter(Boolean)
  if (kind.value === kinds.choice && (!texts.length || new Set(texts).size !== texts.length)) wrong.value.choices = t('fields.choicesWrong')
  const address = f.address.trim()
  if (kind.value === kinds.account && !known.value && address && (address.split(username).length !== 2 || !isLink(address.replace(username, 'username')))) wrong.value.address = t('fields.addressWrong', { name: username })
  if (Object.keys(wrong.value).length) return focusError('#field-form')
  busy.value = true
  try {
    const old = field.value && (JSON.parse(before.value) as typeof f)
    const changed = !old || JSON.stringify([old.choices, old.address]) !== JSON.stringify([f.choices, f.address])
    const data = !changed ? undefined : kind.value === kinds.choice ? await choiceData()
      : kind.value === kinds.account ? { subtype: f.site, ...f.site === 'custom' && address && { url_pattern: address } } : undefined
    const values = { required: f.required, editable_by_user: f.editable, ...!known.value && { name: f.name.trim(), hint: f.hint.trim() }, ...data && { field_data: data } }
    if (field.value) await zulip('patch', '/realm/profile_fields/{field_id}', { path: { field_id: field.value.id }, values: values as never })
    else await zulip('post', '/realm/profile_fields', { values: { ...values, field_type: kind.value } as never })
    open.value = false
    emit('saved')
  } catch (error) {
    if (error instanceof ZulipError && error.message === 'A field with that label already exists.') {
      if (known.value) wrong.value.address = t('fields.taken')
      else wrong.value.name = t('fields.taken')
    } else failed.value = true
  } finally {
    busy.value = false
  }
  if (open.value) void focusError('#field-form')
}
const kindOptions = computed(() => Object.values(kinds).map((value) => ({ value: String(value), label: t(kindName(value)) })))
const siteOptions = computed(() => [...Object.entries(live.sites).map(([value, site]) => ({ value, label: site.text })), { value: 'custom', label: t('fields.otherSite') }])
</script>

<template>
  <AppDialog v-model:open="open" :title="t(field ? 'fields.edit' : 'fields.add')" :dirty="dirty">
    <form id="field-form" novalidate @submit.prevent="save">
      <fieldset :disabled="busy" class="grid min-w-0 gap-4">
      <FormField v-if="!field" :label="t('fields.kind')"><SelectInput v-model="form.kind" :options="kindOptions" /></FormField>
      <FormField v-if="kind === kinds.account && !field" :label="t('fields.site')" :error="known ? wrong.address : undefined"><SelectInput v-model="form.site" :options="siteOptions" /></FormField>
      <p v-if="known && field" class="font-bold wrap-anywhere"><bdi>{{ field.name }}</bdi></p>
      <template v-if="!known">
        <FormField :label="t('field.name')" :error="wrong.name"><TextInput v-model="form.name" dir="auto" autocomplete="off" :maxlength="40" /></FormField>
        <FormField :label="t('fields.hint')" :hint="t('fields.hintText')"><TextInput v-model="form.hint" dir="auto" autocomplete="off" :maxlength="80" /></FormField>
        <FormField v-if="kind === kinds.account" :label="t('fields.address')" :hint="t('fields.addressHint', { name: username, example: `https://example.com/${username}` })" :error="wrong.address"><TextInput v-model="form.address" dir="ltr" autocomplete="off" :maxlength="2048" /></FormField>
      </template>
      <fieldset v-if="kind === kinds.choice" class="min-w-0">
        <legend class="mb-1 font-bold">{{ t('poll.options') }}</legend>
        <ul ref="list" class="grid gap-2">
          <li v-for="(c, i) in form.choices" :key="i" class="flex gap-2">
            <div class="min-w-0 grow"><TextInput v-model="c.text" dir="auto" autocomplete="off" :maxlength="100" :aria-label="`${t('poll.option')} ${i + 1}`" /></div>
            <AppButton v-if="form.choices.length > 1" :aria-label="`${t('groups.remove')} ${i + 1}`" @click="dropChoice(i)">{{ t('groups.remove') }}</AppButton>
          </li>
        </ul>
        <AppButton class="mt-2" @click="addChoice">{{ t('poll.addOption') }}</AppButton>
        <p v-if="field" class="mt-2 text-sm text-muted">{{ t('fields.choicesText') }}</p>
        <div role="alert"><p v-if="wrong.choices" class="mt-2 text-sm font-bold text-accent">{{ wrong.choices }}</p></div>
      </fieldset>
      <div>
        <CheckBox v-model="form.required" :label="t('fields.required')" />
        <CheckBox v-model="form.editable" :label="t('fields.editable')" />
      </div>
      <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
      </fieldset>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="field-form" variant="primary" :busy="busy">{{ t(field ? 'action.save' : 'fields.add') }}</AppButton>
    </template>
  </AppDialog>
</template>
