<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import { groupName, matches, peopleIn, useful, type Group } from '../people/groups'
import type { Choice } from '../ui/search'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import AppButton from '../ui/AppButton.vue'

const props = defineProps<{ groups: Group[]; exclude: number[] }>()
const { t } = useI18n()
const live = useLiveStore()
const people = ref<number[]>([])
const groups = ref<number[]>([])
const excluded = computed(() => new Set(props.exclude))
const names = computed(() => [...live.active].filter(id => !excluded.value.has(id) && !people.value.includes(id))
  .map(id => ({ value: String(id), label: live.people.get(id) || String(id) })))
const choices = computed(() => props.groups.filter(g => useful(g) && !g.deactivated && !groups.value.includes(g.id))
  .map(g => ({ value: String(g.id), label: groupName(g, t) })))
const selected = computed(() => [...new Set([...people.value, ...peopleIn(props.groups.filter(g => !g.deactivated), groups.value)])]
  .filter(id => live.active.has(id) && !excluded.value.has(id)))
function choicesName(id: number) {
  const group = props.groups.find(g => g.id === id)
  return group ? groupName(group, t) : t('state.none')
}
function search(options: Choice[]) {
  return async (query: string) => {
    const found = options.filter(o => matches(o.label, query))
    return { options: found.slice(0, 25), more: found.length > 25 }
  }
}
const findPeople = computed(() => search(names.value))
const findGroups = computed(() => search(choices.value))
defineExpose({ selected })
</script>

<template>
  <div>
  <FormField :label="t('field.person')"><SearchInput :key="people.length" :search="findPeople" @choose="people.push(Number($event.value))" /></FormField>
  <FormField :label="t('groups.group')"><SearchInput :key="groups.length" :search="findGroups" @choose="groups.push(Number($event.value))" /></FormField>
 <div v-if="people.length || groups.length" class="flex flex-wrap gap-2">
  <AppButton v-for="(id, i) in people" :key="id" @click="people.splice(i, 1)">{{ t('groups.remove') }} <bdi>{{ live.people.get(id) }}</bdi></AppButton>
  <AppButton v-for="(id, i) in groups" :key="'g' + id" @click="groups.splice(i, 1)">{{ t('groups.remove') }} <bdi>{{ choicesName(id) }}</bdi></AppButton>
  </div>
  <p role="status">{{ t('groups.count', { members: selected.length }) }}</p>
  </div>
</template>
