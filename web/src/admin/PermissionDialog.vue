<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { groupName, sorted, useful, type Group, type Value } from '../people/groups'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { people } from '../ui/sources'

type Choice = { key: string; label: string; value: Value; everyone: boolean; nobody: boolean }

// Changes who may do one thing, in a group or on the whole server.
const props = defineProps<{ all: readonly Group[]; names: Record<number, string>; save: (key: string, now: Value, old: Value) => Promise<unknown> }>()
const emit = defineEmits<{ changed: [] }>()
const { t, locale } = useI18n()
const open = ref(false)
// The dialog of a group has one of these too, on the same page.
const form = useId()
const chosen = ref<Choice>()
const who = ref('')
const members = ref<{ id: number; name: string }[]>([])
const groups = ref<number[]>([])
const person = ref('')
const inside = ref('')
const before = ref('')
const old = ref<Value>(0)
const busy = ref(false)
const error = ref('')
const state = () => JSON.stringify([who.value, members.value.map((m) => m.id), groups.value])
const dirty = computed(() => state() !== before.value)

const system = computed(() => props.all.filter((g) => g.is_system_group && g.name !== 'role:internet'
  && (g.name !== 'role:everyone' || chosen.value?.everyone) && (g.name !== 'role:nobody' || chosen.value?.nobody)
  // It means the same as all members until there is a waiting time for new ones.
  && (g.name !== 'role:fullmembers' || String(g.id) === who.value)))
const options = computed(() => [...system.value.map((g) => ({ value: String(g.id), label: groupName(g, t) })), { value: 'some', label: t('groups.chosen') }])
const choices = computed(() => sorted(props.all.filter((g) => useful(g) && (g.name !== 'role:everyone' || chosen.value?.everyone) && !g.deactivated && !groups.value.includes(g.id)), locale.value).map((g) => ({ value: String(g.id), label: groupName(g, t) })))
const nameOf = (id: number) => {
  const found = props.all.find((g) => g.id === id)
  return found ? groupName(found, t) : String(id)
}

function begin(which: Choice) {
  if (busy.value) return
  const value = which.value
  chosen.value = which
  old.value = value
  const isSystem = typeof value === 'number' && props.all.some((g) => g.id === value && g.is_system_group)
  who.value = isSystem ? String(value) : 'some'
  members.value = typeof value === 'number' ? [] : value.direct_members.map((id) => ({ id, name: props.names[id] ?? String(id) }))
  groups.value = typeof value === 'number' ? (isSystem ? [] : [value]) : [...value.direct_subgroups]
  person.value = inside.value = error.value = ''
  before.value = state()
  open.value = true
}
defineExpose({ begin })

function addPerson(id: string, name: string) {
  if (!members.value.some((m) => m.id === Number(id))) members.value.push({ id: Number(id), name })
  person.value = ''
}
function addGroup(id: string) {
  groups.value.push(Number(id))
  inside.value = ''
}

async function submit() {
  if (busy.value || !chosen.value) return
  busy.value = true
  error.value = ''
  const value: Value = who.value === 'some' ? { direct_members: members.value.map((m) => m.id), direct_subgroups: groups.value } : Number(who.value)
  try {
    await props.save(chosen.value.key, value, old.value)
    open.value = false
    emit('changed')
  } catch {
    error.value = 'groups.refused'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppDialog v-model:open="open" :title="chosen?.label ?? ''" :dirty="dirty">
    <form :id="form" novalidate @submit.prevent="submit">
      <FormField :label="t('groups.who')"><SelectInput v-model="who" :options="options" /></FormField>
      <template v-if="who === 'some'">
        <FormField :label="t('field.person')"><SearchInput v-model="person" people :search="people" @choose="addPerson($event.value, $event.name ?? $event.label)" /></FormField>
        <FormField :label="t('groups.group')"><SearchInput v-model="inside" :options="choices" @choose="addGroup($event.value)" /></FormField>
        <ul>
          <li v-for="m in members" :key="m.id" class="flex flex-wrap items-center gap-2 border-t border-hair py-2 wrap-anywhere">
            <bdi :id="`allowed-${m.id}`" class="min-w-0 grow">{{ m.name }}</bdi>
            <AppButton :aria-describedby="`allowed-${m.id}`" @click="members = members.filter((o) => o.id !== m.id)">{{ t('groups.remove') }}</AppButton>
          </li>
          <li v-for="id in groups" :key="`g${id}`" class="flex flex-wrap items-center gap-2 border-t border-hair py-2 wrap-anywhere">
            <span :id="`allowed-group-${id}`" class="min-w-0 grow"><bdi>{{ nameOf(id) }}</bdi> · {{ t('groups.group') }}</span>
            <AppButton :aria-describedby="`allowed-group-${id}`" @click="groups = groups.filter((o) => o !== id)">{{ t('groups.remove') }}</AppButton>
          </li>
        </ul>
        <p v-if="!members.length && !groups.length">{{ t('groups.nobody') }}</p>
        <p v-if="groups.length" class="text-muted">{{ t('permissions.handsOn') }}</p>
      </template>
      <p role="alert" class="text-accent wrap-anywhere">{{ error && t(error) }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="form" variant="primary" :disabled="who === 'some' && !members.length && !groups.length && !chosen?.nobody" :busy="busy">{{ t('action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
