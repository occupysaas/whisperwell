<script setup lang="ts">
import { inject, useId } from 'vue'
import { controlClass, fieldKey } from './field'

// A text field that suggests what is there already, and also takes something new.
defineProps<{ options: readonly string[]; most?: number }>()
const emit = defineEmits<{ enter: [] }>()
// A chosen suggestion is in the field only when the key comes up again.
let pressed = false
function down(event: KeyboardEvent) {
  pressed = event.key === 'Enter' && !event.isComposing && event.keyCode !== 229
}
function up() {
  if (pressed) emit('enter')
  pressed = false
}
const model = defineModel<string>({ default: '' })
const field = inject(fieldKey)
const id = useId()
</script>

<template>
  <input
    :id="field?.id"
    v-model="model"
    type="text"
    dir="auto"
    autocomplete="off"
    :list="id"
    :maxlength="most"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    @keydown="down"
    @keyup.enter="up"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
  />
  <datalist :id="id"><option v-for="o in options" :key="o" :value="o" /></datalist>
</template>
