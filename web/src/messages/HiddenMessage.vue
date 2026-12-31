<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'

// Stands in for a message of someone whose messages this person hid.
const emit = defineEmits<{ show: [] }>()
const { t } = useI18n()
</script>

<template>
  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted"><span>{{ t('message.hidden') }}</span><AppButton @click="emit('show')">{{ t('message.show') }}</AppButton></div>
</template>
