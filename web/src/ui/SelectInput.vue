<script setup lang="ts">
import { inject } from 'vue'
import { controlClass, fieldKey } from './field'

defineProps<{ options: readonly { value: string; label: string; disabled?: boolean }[] }>()
const model = defineModel<string>({ default: '' })
const field = inject(fieldKey)
</script>

<template>
  <select
    :id="field?.id"
    v-model="model"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
  >
    <option v-for="o in options" :key="o.value" :value="o.value" :disabled="o.disabled" dir="auto">{{ o.label }}</option>
  </select>
</template>
