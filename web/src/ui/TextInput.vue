<script setup lang="ts">
import { inject } from 'vue'
import { controlClass, fieldKey } from './field'

withDefaults(defineProps<{ type?: 'text' | 'url' | 'email' | 'password' | 'search' | 'date' | 'time' | 'datetime-local' | 'number' }>(), { type: 'text' })
const model = defineModel<string>({ default: '' })
const field = inject(fieldKey)
</script>

<template>
  <input
    :id="field?.id"
    v-model="model"
    :type="type"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
  />
</template>
