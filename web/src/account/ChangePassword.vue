<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import PasswordForm from '../people/PasswordForm.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'

const { t } = useI18n()
const open = ref(false)
const dirty = ref(false)
const saved = ref(false)
function start() {
  dirty.value = saved.value = false
  open.value = true
}
function done() {
  open.value = false
  saved.value = true
}
</script>

<template>
  <section class="min-w-0 wrap-anywhere">
    <h2 class="mb-3 text-lg">{{ t('signIn.password') }}</h2>
    <AppButton @click="start">{{ t('password.change') }}</AppButton>
    <p role="status" class="mt-2">{{ saved ? t('password.saved') : '' }}</p>
    <AppDialog v-model:open="open" :title="t('password.change')" :dirty="dirty">
      <PasswordForm v-if="open" v-model:dirty="dirty" @saved="done" />
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="password-form" variant="primary">{{ t('action.save') }}</AppButton>
      </template>
    </AppDialog>
  </section>
</template>
