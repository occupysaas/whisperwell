<script setup lang="ts">
import { ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import { focusError } from '../app/focus'
import { useUnsaved } from '../app/unsaved'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import FormField from '../ui/FormField.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'

// Setting a password from a link, on a page of its own, or changing it in the
// dialog of ChangePassword, which has the buttons.
const props = defineProps<{ reset?: boolean }>()
const emit = defineEmits<{ saved: [] }>()
const dirty = defineModel<boolean>('dirty', { default: false })
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const current = ref('')
const password = ref('')
const busy = ref(false)
const message = ref('')
const wrong = ref(false)
const invalid = ref(false)
// Whether people can ask for another link themselves.
const again = ref(false)
watchEffect(() => (dirty.value = !!(current.value || password.value)))
useUnsaved(() => !!props.reset && dirty.value)

async function save() {
  if (busy.value) return
  message.value = ''
  wrong.value = again.value = false
  const length = [...password.value].length
  invalid.value = length < 12 || length > 128
  if (invalid.value) return focusError('#password-form')
  busy.value = true
  try {
    const path = '/whisperwell/1/password'
    const { response } = props.reset
      ? await api.POST(path, { body: { token: route.hash.slice(1), password: password.value } })
      : await api.PUT(path, { body: { current: current.value, password: password.value } })
    if (response.ok) {
      current.value = password.value = ''
      if (!props.reset) return emit('saved')
      message.value = 'password.saved'
      dirty.value = false
      await session.load()
      await router.replace('/sign-in')
    } else if (response.status === 429) message.value = 'signIn.limited'
    else if (response.status !== 400) message.value = response.status === 403 ? 'signIn.passwordsOff' : 'error.save'
    else if (props.reset) {
      const { data } = await api.GET('/whisperwell/1/oidc')
      again.value = !!data?.forgotten
      message.value = again.value ? 'password.ended' : 'password.expired'
    }
    else {
      wrong.value = true
      void focusError('#password-form')
    }
  } catch {
    message.value = 'error.save'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="max-w-md">
    <PageHeader v-if="reset" :title="t('password.set')" />
    <form id="password-form" novalidate @submit.prevent="save">
      <FormField v-if="!reset" :label="t('password.current')" :error="wrong ? t('password.wrong') : ''">
        <TextInput v-model="current" type="password" autocomplete="current-password" />
      </FormField>
      <FormField :label="t('password.new')" :hint="invalid ? '' : t('password.length')" :error="invalid ? t('password.length') : ''">
        <TextInput v-model="password" type="password" autocomplete="new-password" />
      </FormField>
      <AppButton v-if="reset" type="submit" variant="primary">{{ t('action.save') }}</AppButton>
      <p role="status" class="mt-2">{{ message && t(message) }}</p>
      <RouterLink v-if="again" to="/forgotten-password" class="inline-flex min-h-11 items-center font-bold text-accent underline">{{ t('forgotten.again') }}</RouterLink>
    </form>
  </div>
</template>
