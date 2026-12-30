<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { catchFocus, focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TextInput from '../ui/TextInput.vue'

type Link = Schemas['SignInLink']
const props = defineProps<{ passwords?: boolean }>()
const { t } = useI18n()
const path = '/whisperwell/1/oidc/link'
const info = ref<Schemas['SignInLinks']>()
const failed = ref(false)
const busy = ref(false)
const open = ref(false)
const action = ref<'oidc.link' | 'oidc.remove'>('oidc.remove')
const chosen = ref<Link>()
const current = ref('')
const error = ref('')
/** Whether changes need the password. Without one that works, being signed in is enough. */
const asks = computed(() => props.passwords !== false && !!info.value?.hasPassword)
const removable = (link: Link) => asks.value || !!info.value?.links.some((l) => l.id !== link.id && l.linked && l.available)

async function load() {
  failed.value = false
  try {
    const { data } = await api.GET(path)
    info.value = data
    failed.value = !data
  } catch {
    failed.value = true
  }
}
onMounted(load)
watch(open, () => {
  current.value = error.value = ''
})

function start(key: typeof action.value, link: Link) {
  if (busy.value) return
  error.value = ''
  action.value = key
  chosen.value = link
  if (key === 'oidc.remove' || asks.value) open.value = true
  else void submit()
}

async function submit() {
  const link = chosen.value
  if (busy.value || !link) return
  error.value = ''
  if (asks.value && !current.value) {
    error.value = 'signIn.passwordMissing'
    return focusError('#oidc-link')
  }
  busy.value = true
  const body = { provider: link.id, current: current.value }
  try {
    if (action.value === 'oidc.link') {
      const { data, response } = await api.POST(path, { body })
      if (data) return location.assign(data.url)
      if (response.status === 409) await done(link)
      else await refused(response.status, 'oidc.linkFailed')
    } else {
      const { response } = await api.DELETE(path, { body })
      if (response.ok || response.status === 404 || response.status === 409) await done(link)
      else await refused(response.status, 'error.save')
    }
  } catch {
    error.value = action.value === 'oidc.link' ? 'oidc.linkFailed' : 'error.save'
  }
  busy.value = false
}
async function refused(status: number, otherwise: string) {
  error.value = status === 400 ? 'password.wrong' : status === 429 ? 'signIn.limited' : otherwise
  if (status === 400) await focusError('#oidc-link')
}
/** Shows how things are now, also if they had changed in another tab. */
async function done(link: Link) {
  await load()
  open.value = false
  void catchFocus(() => document.getElementById('provider-' + link.id))
}
const fieldError = computed(() => ['signIn.passwordMissing', 'password.wrong'].includes(error.value))
</script>

<template>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!info" />
  <template v-else>
    <section v-for="link in info.links" :key="link.id" class="grid min-w-0 justify-items-start gap-3 wrap-anywhere">
      <h2 :id="`provider-${link.id}`" tabindex="-1" class="text-lg tracking-normal normal-case">
        <i18n-t keypath="oidc.provider"><template #name><bdi>{{ link.name }}</bdi></template></i18n-t>
      </h2>
      <p role="status">{{ t(link.linked ? 'oidc.linked' : 'oidc.notLinked') }}</p>
      <p v-if="!link.available">{{ t('oidc.former') }}</p>
      <template v-if="!link.linked">
        <p>{{ t('oidc.about') }}</p>
        <AppButton class="max-w-full" :aria-label="`${t('oidc.link')}, ${link.name}`" @click="start('oidc.link', link)">{{ t('oidc.link') }}</AppButton>
        <p role="alert" class="text-accent">{{ error && !open && chosen?.id === link.id ? t(error) : '' }}</p>
      </template>
      <AppButton v-else-if="removable(link)" class="max-w-full" :aria-label="`${t('oidc.remove')}, ${link.name}`" @click="start('oidc.remove', link)">{{ t('oidc.remove') }}</AppButton>
      <!-- Without passwords, the link is the only way in. -->
      <p v-else-if="passwords">{{ t('oidc.passwordNeeded') }}</p>
    </section>
    <AppDialog v-model:open="open" :title="t(action)" :dirty="!!current">
      <form id="oidc-link" novalidate @submit.prevent="submit">
        <p v-if="chosen" class="mb-2 font-bold wrap-anywhere"><bdi>{{ chosen.name }}</bdi></p>
        <p class="mb-4">{{ t(action === 'oidc.link' ? 'oidc.linkHint' : 'oidc.warning') }}</p>
        <FormField v-if="asks" :label="t('password.current')" :hint="error === 'password.wrong' ? t('oidc.passwordNeeded') : ''" :error="fieldError ? t(error) : ''">
          <TextInput v-model="current" type="password" autocomplete="current-password" />
        </FormField>
        <p role="alert" class="text-accent">{{ error && !fieldError ? t(error) : '' }}</p>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" form="oidc-link" :variant="action === 'oidc.link' ? 'primary' : 'danger'">{{ t(action) }}</AppButton>
      </template>
    </AppDialog>
  </template>
</template>
