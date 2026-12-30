<script setup lang="ts">
import { onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { allowedNames, loadGroups, type Group, type Value } from '../people/groups'
import { useNames } from '../people/names'
import { always, loadPermissions, permissionLabels, type Permission } from '../people/permissions'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PermissionDialog from './PermissionDialog.vue'

// Who may do what on the whole server. Each change is saved at once.
const { t } = useI18n()
const session = useSessionStore()
const dialog = useTemplateRef<InstanceType<typeof PermissionDialog>>('dialog')
const permissions = ref<Permission[]>()
const groups = ref<Group[]>([])
const failed = ref(false)
const { names, learn } = useNames()

async function load() {
  failed.value = false
  try {
    const [found, all] = await Promise.all([loadPermissions(), loadGroups()])
    // First the names, or numbers would stand there for a moment.
    await learn(found.map((p) => p.value))
    groups.value = all
    permissions.value = found
  } catch {
    failed.value = true
  }
}
onMounted(load)

async function save(name: string, now: Value, old: Value) {
  const { response } = await api.PUT('/whisperwell/1/permissions/{name}', { params: { path: { name } }, body: { new: now, old } })
  if (!response.ok) throw new Error()
}
const label = (p: Permission) => t(permissionLabels[p.name] ?? p.name)
</script>

<template>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!permissions" />
  <template v-else>
    <p class="mb-4">{{ t('permissions.text') }}</p>
    <ul>
      <li v-for="p in permissions" :key="p.name" class="flex flex-wrap items-center gap-2 border-t border-hair py-3 wrap-anywhere">
        <div class="min-w-0 grow basis-64">
          <p :id="`permission-${p.name}`" class="font-bold">{{ label(p) }}</p>
          <p v-for="(who, i) in allowedNames(groups, p.value, names, t)" :key="i"><bdi>{{ who }}</bdi></p>
          <p v-if="always.includes(p.name)" class="text-muted">{{ t('permissions.always') }}</p>
          <p v-if="p.owners && !session.owner" class="text-muted">{{ t('permissions.owners') }}</p>
        </div>
        <AppButton v-if="!p.owners || session.owner" :aria-describedby="`permission-${p.name}`" @click="dialog?.begin({ key: p.name, label: label(p), value: p.value, everyone: p.everyone, nobody: p.nobody })">{{ t('groups.change') }}</AppButton>
      </li>
    </ul>
  </template>
  <PermissionDialog ref="dialog" :all="groups" :names="names" :save="save" @changed="load" />
</template>
