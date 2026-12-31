<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { focusError } from '../app/focus'
import { useLiveStore } from '../live/live'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { matches } from './groups'
import { choicesOf, isLink, kinds, longest, peopleOf, wantsLink, type ProfileField, type Said } from './profile'

// Changes what someone says in their profile. Administrators can do it for others.
const props = defineProps<{ id: string; person: number; fields: readonly ProfileField[]; said: Record<string, Said> }>()
const emit = defineEmits<{ saved: [] }>()
const busy = defineModel<boolean>('busy', { required: true })
const { t } = useI18n()
const live = useLiveStore()
const session = useSessionStore()
const text = ref<Record<number, string>>(Object.fromEntries(props.fields.map((f) => [f.id, props.said[f.id]?.value ?? ''])))
const people = ref<Record<number, number[]>>(Object.fromEntries(props.fields.filter((f) => f.type === kinds.people).map((f) => [f.id, peopleOf(props.said[f.id])])))
const wrong = ref<Record<number, string>>({})
const failed = ref(false)

const open = (f: ProfileField) => f.editable_by_user || session.administrator
const now = (f: ProfileField) => (f.type === kinds.people ? (people.value[f.id]!.length ? JSON.stringify(people.value[f.id]) : '') : text.value[f.id]!.trim())
const changes = computed(() => props.fields.filter((f) => open(f) && now(f) !== (f.type === kinds.people && !peopleOf(props.said[f.id]).length ? '' : props.said[f.id]?.value ?? '')))
const dirty = computed(() => changes.value.length > 0)
defineExpose({ dirty })
const hint = (f: ProfileField) => [f.hint, !open(f) ? t('profile.closed') : f.required && t('profile.required')].filter(Boolean).join(' · ')

const search = (f: ProfileField) => (query: string) => {
  const all = [...live.active].filter((id) => !people.value[f.id]!.includes(id) && !live.bots.has(id)).map((id) => ({ value: String(id), label: live.people.get(id) || String(id) })).filter((p) => matches(p.label, query))
  return Promise.resolve({ options: all.slice(0, 25), more: all.length > 25 })
}

async function save() {
  if (busy.value) return
  failed.value = false
  wrong.value = Object.fromEntries(changes.value.filter((f) => now(f) && wantsLink(f, live.sites) && !isLink(now(f))).map((f) => [f.id, t('profile.badLink')]))
  if (Object.keys(wrong.value).length) return focusError('#' + props.id)
  busy.value = true
  const values = changes.value.map((f) => ({ id: f.id, value: now(f) && f.type === kinds.people ? people.value[f.id]! : now(f) }))
  try {
    if (props.person === live.me) {
      const given = values.filter((v) => v.value.length)
      const gone = values.filter((v) => !v.value.length).map((v) => v.id)
      if (given.length) await zulip('patch', '/users/me/profile_data', { values: { data: given } as never })
      if (gone.length) await zulip('delete', '/users/me/profile_data', { values: { data: gone } as never })
    } else if (values.length) await zulip('patch', '/users/{user_id}', { path: { user_id: props.person }, values: { profile_data: values } as never })
    emit('saved')
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
  if (failed.value) void focusError('#' + props.id)
}
</script>

<template>
  <form :id="id" novalidate class="grid gap-4" @submit.prevent="save">
    <FormField v-for="f in fields" :key="f.id" :label="f.name" :hint="hint(f) || undefined" :error="wrong[f.id]">
      <TextArea v-if="f.type === kinds.paragraph" v-model="text[f.id]" :maxlength="longest(f.type)" :disabled="!open(f)" />
      <SelectInput v-else-if="f.type === kinds.choice" v-model="text[f.id]" :disabled="!open(f)" :options="[{ value: '', label: t('state.none') }, ...choicesOf(f)]" />
      <template v-else-if="f.type === kinds.people">
        <SearchInput :key="people[f.id]!.length" people :disabled="!open(f)" :search="search(f)" @choose="people[f.id]!.push(Number($event.value))" />
        <ul v-if="people[f.id]!.length" class="mt-2 flex flex-wrap gap-2">
          <li v-for="(one, i) in people[f.id]" :key="one"><AppButton :disabled="!open(f)" @click="people[f.id]!.splice(i, 1)">{{ t('groups.remove') }} <bdi>{{ live.people.get(one) || t('messages.unknown') }}</bdi></AppButton></li>
        </ul>
      </template>
      <TextInput v-else v-model="text[f.id]" :type="f.type === kinds.date ? 'date' : 'text'" :dir="wantsLink(f, live.sites) ? 'ltr' : 'auto'" autocomplete="off" :maxlength="longest(f.type)" :disabled="!open(f)" />
    </FormField>
    <p role="alert" class="font-bold text-accent">{{ failed ? t('error.save') : '' }}</p>
  </form>
</template>
