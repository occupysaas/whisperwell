<script setup lang="ts">
import { inject } from 'vue'
import { controlClass, fieldKey } from './field'

const model = defineModel<string>({ default: '' })
const field = inject(fieldKey)
</script>

<template>
  <textarea
    :id="field?.id"
    v-model="model"
    rows="5"
    dir="auto"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
    class="h-auto min-h-32 resize-y py-2"
  />
</template>
