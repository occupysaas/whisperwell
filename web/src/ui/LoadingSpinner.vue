<script setup lang="ts">
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
</script>

<template>
  <div role="status" class="flex items-center gap-3 py-6 text-muted">
    <span class="size-6 shrink-0 animate-spin rounded-full border-4 border-hair border-t-accent motion-reduce:animate-none" aria-hidden="true" />
    {{ t('state.loading') }}
  </div>
</template>
