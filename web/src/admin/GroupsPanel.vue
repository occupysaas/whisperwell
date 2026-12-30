<script setup lang="ts">
import { onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { catchFocus, focusError } from '../app/focus'
import ManagedBy from '../people/ManagedBy.vue'
import { groupsProvider } from '../people/provider'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TextInput from '../ui/TextInput.vue'
import GroupDialog from './GroupDialog.vue'

type Group = Schemas['ManagedGroup']
type Action = 'groups.add' | 'groups.rename' | 'groups.delete'
const { t } = useI18n()
const top = useTemplateRef<HTMLElement>('top')
const list = ref<Group[]>()
const provider = ref('')
const failed = ref(false)
const open = ref(false)
const action = ref<Action>('groups.add')
const chosen = ref<Group>()
const members = ref(false)
const name = ref('')
const nameError = ref('')
const error = ref('')
const busy = ref(false)

async function load() {
  failed.value = false
  try {
    const [{ data }, by] = await Promise.all([api.GET('/whisperwell/1/group'), groupsProvider()])
    provider.value = by
    list.value = data
    failed.value = !data
  } catch {
    failed.value = true
  }
}
onMounted(load)

function begin(kind: Action, group?: Group) {
  if (busy.value) return
  action.value = kind
  chosen.value = group
  name.value = group?.name ?? ''
  nameError.value = error.value = ''
  open.value = true
}
function show(group: Group) {
  chosen.value = group
  members.value = true
}

async function save() {
  if (busy.value) return
  const wanted = name.value.trim()
  const params = { path: { groupId: chosen.value?.groupId ?? 0 } }
  nameError.value = error.value = ''
  if (!wanted || [...wanted].length > 255) {
    nameError.value = 'groups.nameWrong'
    return focusError('#group')
  }
  busy.value = true
  try {
    const { response } = action.value === 'groups.add' ? await api.POST('/whisperwell/1/group', { body: { name: wanted } })
      : action.value === 'groups.rename' ? await api.PUT('/whisperwell/1/group/{groupId}', { params, body: { name: wanted } })
        : await api.DELETE('/whisperwell/1/group/{groupId}', { params })
    if (response.ok) {
      await load()
      open.value = false
      void catchFocus(() => top.value?.querySelector('button'))
    } else if (response.status === 400 && action.value !== 'groups.delete') nameError.value = 'groups.taken'
    else error.value = response.status === 404 ? 'groups.missing' : 'error.save'
  } catch {
    error.value = 'error.save'
  } finally {
    busy.value = false
  }
  if (nameError.value) void focusError('#group')
}
</script>

<template>
  <div ref="top" class="mb-4"><AppButton variant="primary" @click="begin('groups.add')">{{ t('groups.add') }}</AppButton></div>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!list" />
  <ul v-else>
    <li v-for="g in list" :key="g.groupId" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
      <div class="min-w-0 grow basis-64">
        <p :id="`group-${g.groupId}`" class="font-bold"><bdi>{{ g.name }}</bdi> · {{ t('groups.count', { members: g.members }) }}</p>
        <p v-if="g.builtIn" class="text-muted">{{ t('groups.builtIn') }}</p>
        <ManagedBy v-if="g.managed" class="text-muted" :provider="provider" />
      </div>
      <AppButton :aria-describedby="`group-${g.groupId}`" @click="show(g)">{{ t('groups.members') }}</AppButton>
      <template v-if="!g.builtIn">
        <AppButton :aria-describedby="`group-${g.groupId}`" @click="begin('groups.rename', g)">{{ t('groups.rename') }}</AppButton>
        <AppButton :aria-describedby="`group-${g.groupId}`" @click="begin('groups.delete', g)">{{ t('groups.delete') }}</AppButton>
      </template>
    </li>
  </ul>
  <GroupDialog v-if="chosen" :key="chosen.groupId" v-model:open="members" :group="chosen" :provider="provider" @changed="load" />
  <AppDialog v-model:open="open" :title="t(action)" :dirty="action !== 'groups.delete' && name !== (chosen?.name ?? '')">
    <form id="group" novalidate @submit.prevent="save">
      <template v-if="action === 'groups.delete'">
        <p class="mb-3 wrap-anywhere"><bdi class="font-bold">{{ chosen?.name }}</bdi></p>
        <p>{{ t('groups.deleteText') }}</p>
      </template>
      <FormField v-else :label="t('field.name')" :error="nameError && t(nameError)"><TextInput v-model="name" dir="auto" autocomplete="off" /></FormField>
      <p role="alert" class="text-accent wrap-anywhere">{{ error && t(error) }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="group" :variant="action === 'groups.delete' ? 'danger' : 'primary'" :busy="busy">{{ t(action) }}</AppButton>
    </template>
  </AppDialog>
</template>
