<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useSessionStore } from '../stores/session'

// Channels come with W3. Until then the list is always empty.
const { t } = useI18n()
const session = useSessionStore()
</script>

<template>
  <h2 class="px-4 text-sm text-muted">{{ t('nav.channels') }}</h2>
  <p class="px-4 py-2 text-muted">{{ t('channels.empty') }}</p>
  <RouterLink v-if="session.administrator" to="/administration" class="mt-4 flex min-h-11 items-center border-s-4 border-transparent ps-3 pe-4 font-bold hover:bg-tag focus-visible:-outline-offset-3">{{ t('admin.title') }}</RouterLink>
</template>
