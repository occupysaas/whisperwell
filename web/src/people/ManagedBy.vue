<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineProps<{ provider: string }>()
const { t } = useI18n()
</script>

<template>
  <i18n-t v-if="provider" keypath="groups.managedBy" tag="p"><template #name><bdi>{{ provider }}</bdi></template></i18n-t>
  <p v-else>{{ t('groups.managed') }}</p>
</template>
