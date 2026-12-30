<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import EmptyState from '../ui/EmptyState.vue'

const { t } = useI18n()
</script>

<template>
  <h1 tabindex="-1" class="sr-only">{{ t('nav.home') }}</h1>
  <EmptyState quiet :title="t('home.title')" :text="t('home.text')" />
</template>
