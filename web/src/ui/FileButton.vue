<script setup lang="ts">
import { useTemplateRef } from 'vue'
import AppButton from './AppButton.vue'
import IconButton from './IconButton.vue'

// Lets someone choose files. The same file can be chosen again afterwards. `text` makes it
// a button with words instead of an icon. `accept` lists types: then it's one file.
defineProps<{ label: string; text?: boolean; accept?: string; busy?: boolean }>()
const emit = defineEmits<{ files: [files: File[]] }>()
const input = useTemplateRef<HTMLInputElement>('input')
const root = useTemplateRef<HTMLElement>('root')
defineExpose({ focus: () => root.value?.querySelector('button')?.focus() })
function chosen() {
  emit('files', [...input.value!.files ?? []])
  input.value!.value = ''
}
</script>

<template>
  <span ref="root" class="contents">
    <AppButton v-if="text" :busy="busy" @click="busy || input?.click()">{{ label }}</AppButton>
    <IconButton v-else icon="clip" :label="label" @click="input?.click()" />
    <input ref="input" type="file" :accept="accept" :multiple="!accept" hidden @change="chosen">
  </span>
</template>
