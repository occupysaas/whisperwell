<script setup lang="ts">
import { useTemplateRef } from 'vue'
import IconButton from './IconButton.vue'

// Lets someone choose files. The same file can be chosen again afterwards.
defineProps<{ label: string }>()
const emit = defineEmits<{ files: [files: File[]] }>()
const input = useTemplateRef<HTMLInputElement>('input')
function chosen() {
  emit('files', [...input.value!.files ?? []])
  input.value!.value = ''
}
</script>

<template>
  <IconButton icon="clip" :label="label" @click="input?.click()" />
  <input ref="input" type="file" multiple hidden @change="chosen" />
</template>
