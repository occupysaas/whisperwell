<script setup lang="ts">
// Puts fields and buttons side by side. Every item shares three lines: label,
// control and message. So a button sits level with its inputs whatever the
// labels, hints and errors do, and also after wrapping on a phone.
// Use FormField and FormActions inside it, never your own alignment.
// The editor toolbar has an accessible label but no visible label or message.
defineProps<{ toolbar?: boolean }>()
</script>

<template>
  <div :class="toolbar ? 'form-toolbar flex flex-wrap items-start gap-1 [&>.form-item>label]:sr-only' : 'form-row'" data-form-row>
    <slot />
  </div>
</template>

<style>
.form-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 14rem), 1fr));
  column-gap: 1rem;
}
.form-item {
  display: grid;
  min-width: 0;
  grid-template-rows: auto auto auto;
  align-content: start;
  padding-block-end: 1rem;
}
.form-row > .form-item {
  grid-row: span 3;
  grid-template-rows: subgrid;
}
.form-toolbar > .form-item {
  padding-block-end: 0;
}
.form-item > .form-label {
  grid-row: 1;
  align-self: end;
  padding-block-end: 0.25rem;
}
.form-item > .form-control {
  grid-row: 2;
}
.form-item > .form-message {
  grid-row: 3;
  padding-block-start: 0.25rem;
}
.form-toolbar > .form-item > .form-message {
  padding-block-start: 0;
}
</style>
