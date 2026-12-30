<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import EmptyState from '../ui/EmptyState.vue'
import PageHeader from '../ui/PageHeader.vue'
const { t } = useI18n()
</script>

<template>
  <PageHeader :title="t('notFound.title')" />
  <EmptyState :title="t('notFound.text')">
    <RouterLink to="/" class="text-accent underline hover:text-accent-hover">{{ t('notFound.home') }}</RouterLink>
  </EmptyState>
</template>
