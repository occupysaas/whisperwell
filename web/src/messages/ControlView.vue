<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import PickList from '../ui/PickList.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { severalIn, type Control } from './parts'

// One thing to click or choose, in our own look. `chosen` is what is chosen now.
const props = defineProps<{ control: Control; chosen: readonly string[]; disabled?: boolean; busy?: boolean }>()
const emit = defineEmits<{ use: [values: string[]] }>()
const { t, locale } = useI18n()
const live = useLiveStore()
const several = computed(() => severalIn(props.control))
const kind = computed(() => props.control.kind.replace(/^multi_/, ''))
const options = computed(() => (props.control.options ?? []).map((o) => ({ value: o.value, label: o.group ? `${o.group}: ${o.text}` : o.text, hint: o.hint })))
const people = computed(() => kind.value === 'users_select')
const label = computed(() => {
  const own = props.control.label || props.control.text
  return own || t({ users_select: 'parts.person', channels_select: 'parts.channel', conversations_select: 'parts.channel', datepicker: 'parts.date', timepicker: 'parts.time', overflow: 'parts.more' }[kind.value] ?? 'parts.choose')
})
const style = computed(() => (props.control.style === 'primary' || props.control.style === 'danger' ? props.control.style : 'secondary'))

const full = computed(() => several.value && !!props.control.most && props.chosen.length >= props.control.most)
function toggle(value: string) {
  const without = props.chosen.filter((v) => v !== value)
  emit('use', without.length < props.chosen.length ? without : several.value ? [...props.chosen, value] : [value])
}
function useMenu(value: string) {
  const url = props.control.options?.find((o) => o.value === value)?.url
  if (url) window.open(url, '_blank', 'noopener,noreferrer')
  emit('use', [value])
}

// People and channels can be very many, so they have a field to search in.
const picking = ref(false)
const text = ref('')
const nameOf = (id: string) => (people.value ? live.people.get(Number(id)) : live.channels.get(Number(id))?.name) ?? t(people.value ? 'messages.unknown' : 'parts.unknownChannel')
const found = computed(() => {
  const want = text.value.trim().toLocaleLowerCase(locale.value)
  const all = people.value ? [...live.people].map(([id, name]) => ({ key: String(id), name })) : [...live.channels].filter(([, c]) => !c.archived).map(([id, c]) => ({ key: String(id), name: c.name }))
  return all.filter((o) => !props.chosen.includes(o.key) && o.name.toLocaleLowerCase(locale.value).includes(want)).sort((a, b) => a.name.localeCompare(b.name, locale.value)).slice(0, 50)
})
function open() {
  text.value = ''
  picking.value = true
}
function pick(key: string) {
  picking.value = false
  toggle(key)
}
</script>

<template>
  <AppButton v-if="kind === 'button' && control.url" :href="control.url" target="_blank" rel="noopener noreferrer" :aria-label="control.label" @click="emit('use', [])"><bdi>{{ control.text }}</bdi></AppButton>
  <AppButton v-else-if="kind === 'button'" :variant="style" :disabled="disabled" :busy="busy" :aria-label="control.label" @click="emit('use', [])"><bdi>{{ control.text }}</bdi></AppButton>
  <ChoiceMenu v-else-if="kind === 'overflow'" icon="more" :label="label" :options="options" @choose="useMenu" />
  <fieldset v-else-if="kind === 'checkboxes' || kind === 'static_select' && several" :disabled="disabled" class="max-h-72 min-w-0 basis-full overflow-y-auto">
    <legend class="font-bold"><bdi>{{ label }}</bdi></legend>
    <CheckBox v-for="o in options" :key="o.value" :model-value="chosen.includes(o.value)" :hint="o.hint" :disabled="full && !chosen.includes(o.value)" @update:model-value="toggle(o.value)"><bdi>{{ o.label }}</bdi></CheckBox>
  </fieldset>
  <SelectInput v-else-if="kind === 'static_select' || kind === 'radio_buttons'" :model-value="chosen[0] ?? ''" :options="[{ value: '', label, disabled: true }, ...options]" :aria-label="label" :disabled="disabled" class="max-w-full sm:w-auto" @update:model-value="emit('use', [$event])" />
  <TextInput v-else-if="kind === 'datepicker' || kind === 'timepicker'" :key="chosen[0]" :model-value="chosen[0] ?? ''" :type="kind === 'datepicker' ? 'date' : 'time'" :aria-label="label" :title="label" :disabled="disabled" class="max-w-full sm:w-auto" @change="emit('use', ($event.target as HTMLInputElement).value ? [($event.target as HTMLInputElement).value] : [])" />
  <div v-else-if="people || kind === 'channels_select' || kind === 'conversations_select'" role="group" :aria-label="label" class="flex min-w-0 flex-wrap gap-2">
    <template v-if="several">
      <AppButton v-for="id in chosen" :key="id" :disabled="disabled" :aria-label="t('parts.remove', { name: nameOf(id) })" @click="toggle(id)"><bdi>{{ nameOf(id) }}</bdi><span aria-hidden="true">×</span></AppButton>
    </template>
    <AppButton :disabled="disabled || full" :busy="busy" aria-haspopup="dialog" @click="open"><bdi>{{ several || !chosen[0] ? label : nameOf(chosen[0]) }}</bdi></AppButton>
    <AppDialog v-model:open="picking" :title="label"><PickList v-model="text" :label="label" :options="found" :none="t('picker.none')" @pick="pick($event.key)" /></AppDialog>
  </div>
</template>
