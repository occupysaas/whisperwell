<script setup lang="ts">
import { computed, onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { groupsConnected } from '../people/provider'
import { groupName, loadGroups, matches, peopleIn, sorted, useful, type Group } from '../people/groups'
import ManagedBy from '../people/ManagedBy.vue'
import { held, loadPermissions } from '../people/permissions'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import GroupDialog from './GroupDialog.vue'
import GroupForm from './GroupForm.vue'

const { t, locale } = useI18n()
const session = useSessionStore()
const editor = useTemplateRef<InstanceType<typeof GroupForm>>('editor')
const all = ref<Group[]>()
const connected = ref<{ provider: string; groups: number[] }>({ provider: '', groups: [] })
const permissions = ref<string[]>([])
const failed = ref(false)
const query = ref('')
const shown = ref('active')
const chosen = ref<number>()
const open = ref(false)
const group = computed(() => all.value?.find((g) => g.id === chosen.value))
const list = computed(() => sorted((all.value ?? []).filter((g) => useful(g) && (shown.value === 'all' || g.deactivated === (shown.value === 'inactive')) && matches(groupName(g, t), query.value)), locale.value))

async function load() {
  failed.value = false
  try {
    const [groups, managed, rights] = await Promise.all([loadGroups(), groupsConnected(), loadPermissions()])
    permissions.value = held(rights, groups, session.user?.userId)
    connected.value = managed
    all.value = groups
  } catch {
    failed.value = true
  }
}
onMounted(load)

function show(id: number) {
  chosen.value = id
  open.value = true
}
async function made(id: number) {
  await load()
  if (group.value?.id !== id) show(id)
}
</script>

<template>
  <FormRow>
    <FormField :label="t('groups.find')"><TextInput v-model="query" type="search" dir="auto" /></FormField>
    <FormField :label="t('people.show')"><SelectInput v-model="shown" :options="[{ value: 'active', label: t('people.active') }, { value: 'inactive', label: t('people.inactive') }, { value: 'all', label: t('people.all') }]" /></FormField>
    <FormActions v-if="!all || permissions.includes('can_create_groups')"><AppButton variant="primary" :disabled="!all" @click="editor?.begin()">{{ t('groups.add') }}</AppButton></FormActions>
  </FormRow>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!all" />
  <EmptyState v-else-if="!list.length" :title="t('picker.none')" />
  <ul v-else>
    <li v-for="g in list" :key="g.id" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
      <div class="min-w-0 grow basis-64">
        <p :id="`group-${g.id}`" class="font-bold"><bdi>{{ groupName(g, t) }}</bdi> · {{ t('groups.count', { members: peopleIn(all, [g.id]).size }) }}<template v-if="g.deactivated"> · {{ t('people.inactive') }}</template></p>
        <p v-if="g.is_system_group" class="text-muted">{{ t('groups.builtIn') }}</p>
        <p v-else-if="g.description" class="text-muted" dir="auto">{{ g.description }}</p>
        <ManagedBy v-if="connected.groups.includes(g.id)" class="text-muted" :provider="connected.provider" />
      </div>
      <AppButton :aria-describedby="`group-${g.id}`" @click="show(g.id)">{{ t('groups.open') }}</AppButton>
    </li>
  </ul>
  <GroupDialog v-if="group && all" :key="group.id" v-model:open="open" :group="group" :all="all" :permissions="permissions" :managed="connected.groups.includes(group.id)" :provider="connected.provider" @changed="load" />
  <GroupForm ref="editor" :all="all ?? []" @saved="made" />
</template>
