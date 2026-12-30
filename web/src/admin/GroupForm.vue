<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip } from '../api/zulip'
import { focusError } from '../app/focus'
import { nameProblem, type Group } from '../people/groups'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'

// Makes a group, or changes its name and description.
const props = defineProps<{ all: readonly Group[] }>()
const emit = defineEmits<{ saved: [id: number] }>()
const { t } = useI18n()
const open = ref(false)
const group = ref<Group>()
const name = ref('')
const description = ref('')
const nameError = ref('')
const error = ref('')
const busy = ref(false)
const dirty = computed(() => name.value !== (group.value?.name ?? '') || description.value !== (group.value?.description ?? ''))

function begin(of?: Group) {
  if (busy.value) return
  group.value = of
  name.value = of?.name ?? ''
  description.value = of?.description ?? ''
  nameError.value = error.value = ''
  open.value = true
}
defineExpose({ begin })

async function save() {
  if (busy.value) return
  const values = { name: name.value.trim(), description: description.value.trim() }
  error.value = ''
  nameError.value = nameProblem(props.all, values.name, group.value?.id)
  if (nameError.value) return focusError('#group-form')
  busy.value = true
  try {
    let id = group.value?.id
    if (id === undefined) id = (await zulip('post', '/user_groups/create', { values: { ...values, members: [] } })).group_id as number
    else await zulip('patch', '/user_groups/{user_group_id}', { path: { user_group_id: id }, values })
    open.value = false
    emit('saved', id)
  } catch {
    error.value = 'groups.refused'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t(group ? 'groups.edit' : 'groups.add')" :dirty="dirty">
    <form id="group-form" novalidate @submit.prevent="save">
      <FormField :label="t('field.name')" :error="nameError && t(nameError)"><TextInput v-model="name" dir="auto" autocomplete="off" /></FormField>
      <FormField :label="t('field.description')"><TextArea v-model="description" dir="auto" /></FormField>
      <p role="alert" class="text-accent wrap-anywhere">{{ error && t(error) }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="group-form" variant="primary" :busy="busy">{{ t(group ? 'action.save' : 'groups.add') }}</AppButton>
    </template>
  </AppDialog>
</template>
