<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { useDates } from '../app/dates'
import { catchFocus, focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{ passwords?: boolean }>()
const PATH = '/whisperwell/1/tokens'
const { t } = useI18n()
const { formatDay } = useDates()
const tokens = ref<Schemas['ApiToken'][]>()
const loadFailed = ref(false)

async function load() {
  loadFailed.value = false
  let found
  try {
    found = (await api.GET(PATH)).data
  } catch {
    // Handled below, like an answer without data.
  }
  tokens.value = found
  loadFailed.value = !found
}
onMounted(load)

const creating = ref(false)
const current = ref('')
const proofError = ref('')
const name = ref('')
const nameError = ref('')
const created = ref('')
const copied = ref(false)
const section = useTemplateRef<HTMLElement>('section')
const result = useTemplateRef<HTMLElement>('result')
const canCopy = !!navigator.clipboard // only on HTTPS and on this computer
const busy = ref(false)
const actionFailed = ref(false)

watch(creating, (open) => {
  if (!open) current.value = proofError.value = created.value = ''
})
onBeforeUnmount(() => (creating.value = false))
function startCreating() {
  name.value = nameError.value = created.value = ''
  copied.value = actionFailed.value = false
  creating.value = true
}
async function create() {
  if (busy.value) return
  proofError.value = nameError.value = ''
  if (!name.value.trim() || [...name.value.trim()].length > 100) {
    nameError.value = t('tokens.nameError')
    return focusError('#create-token')
  }
  busy.value = true
  actionFailed.value = false
  try {
    const { data, response } = await api.POST(PATH, { body: { name: name.value, current: current.value } })
    current.value = ''
    if (data) {
      if (!creating.value) {
        // Cancelled meanwhile. Nobody saw the key, so nobody can use it.
        await api.DELETE(`${PATH}/{tokenId}`, { params: { path: { tokenId: data.id } } }).catch(() => {})
        return void load()
      }
      void load()
      created.value = data.token
      // The button that had focus is gone, so go to the token, ready to copy.
      await nextTick()
      result.value?.querySelector('input')?.select()
    } else if (response.status === 400 || response.status === 429) {
      proofError.value = response.status === 429 ? t('signIn.limited') : props.passwords ? t('password.wrong') : t('tokens.proof')
      await focusError('#create-token')
    } else actionFailed.value = true
  } catch {
    actionFailed.value = true
  } finally {
    busy.value = false
  }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(created.value)
    copied.value = true
  } catch {
    // Not allowed. The token can still be selected.
  }
}

const removing = ref(false)
const chosen = ref<Schemas['ApiToken']>()
function startRemoving(token?: Schemas['ApiToken']) {
  chosen.value = token
  actionFailed.value = false
  removing.value = true
}
async function remove() {
  if (busy.value) return
  busy.value = true
  actionFailed.value = false
  try {
    const { response } = chosen.value
      ? await api.DELETE(`${PATH}/{tokenId}`, { params: { path: { tokenId: chosen.value.id } } })
      : await api.DELETE(PATH)
    // 404: it was deleted somewhere else, which is just as good.
    if (response.ok || (chosen.value && response.status === 404)) {
      removing.value = false
      await load()
      // The button that asked is gone with its token.
      void catchFocus(() => section.value?.querySelector('button'))
    } else actionFailed.value = true
  } catch {
    actionFailed.value = true
  }
  busy.value = false
}
</script>

<template>
  <section ref="section">
    <div class="mb-2 flex flex-wrap items-center gap-4">
      <h2 class="min-w-0 grow text-lg">{{ t('tokens.title') }}</h2>
      <AppButton :disabled="busy" @click="startCreating">{{ t('tokens.create') }}</AppButton>
      <AppButton variant="danger" :disabled="busy" @click="startRemoving()">{{ t('tokens.endOthers') }}</AppButton>
    </div>
    <p class="mb-4 max-w-prose text-muted">{{ t('tokens.about') }}</p>
    <EmptyState v-if="loadFailed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!tokens" />
    <EmptyState v-else-if="tokens.length === 0" :title="t('tokens.empty')" />
    <ul v-else class="border-t border-hair">
      <li v-for="token in tokens" :key="token.id" class="flex items-center gap-4 border-b border-hair py-3">
        <div class="min-w-0 grow wrap-anywhere">
          <p :id="`token-${token.id}`" class="font-bold"><bdi>{{ token.name }}</bdi></p>
          <p class="text-sm text-muted">{{ token.program ? t('tokens.program') : t('invitations.never') }} · {{ t('tokens.created', { date: formatDay(token.created) }) }} · {{ token.lastUsed ? t('tokens.lastUsed', { date: formatDay(token.lastUsed) }) : t('tokens.neverUsed') }}</p>
        </div>
        <AppButton variant="danger" :disabled="busy" :aria-describedby="`token-${token.id}`" @click="startRemoving(token)">{{ t('action.delete') }}</AppButton>
      </li>
    </ul>

    <AppDialog v-model:open="creating" :title="created ? t('tokens.new') : t('tokens.create')" :dirty="!created && name !== ''">
      <div v-if="created" ref="result">
        <FormRow>
          <FormField :label="t('tokens.token')" :hint="t('tokens.newHint')"><TextInput :model-value="created" readonly dir="ltr" /></FormField>
          <FormActions v-if="canCopy"><AppButton @click="copy">{{ copied ? t('tokens.copied') : t('tokens.copy') }}</AppButton><p role="status" class="sr-only">{{ copied ? t('tokens.copied') : '' }}</p></FormActions>
        </FormRow>
      </div>
      <form v-else id="create-token" novalidate @submit.prevent="create">
        <FormField :label="t('tokens.name')" :hint="t('tokens.nameHint')" :error="nameError"><TextInput v-model="name" autocomplete="off" /></FormField>
        <FormField v-if="passwords" :label="t('password.current')" :hint="t('tokens.proof')" :error="proofError">
          <TextInput v-model="current" type="password" autocomplete="current-password" />
        </FormField>
        <p v-else-if="!proofError" role="status">{{ t('tokens.proof') }}</p>
      </form>
      <div role="alert"><p v-if="!passwords && proofError" class="font-bold text-accent">{{ proofError }}</p><p v-else-if="actionFailed" class="font-bold text-accent">{{ t('error.connection') }}</p></div>
      <template #footer>
        <AppButton v-if="created" variant="primary" @click="creating = false">{{ t('action.close') }}</AppButton>
        <template v-else>
          <AppButton @click="creating = false">{{ t('action.cancel') }}</AppButton>
          <AppButton type="submit" :busy :disabled="busy" form="create-token" variant="primary">{{ t('tokens.create') }}</AppButton>
        </template>
      </template>
    </AppDialog>

    <AppDialog v-model:open="removing" :title="chosen ? t('tokens.deleteTitle') : t('tokens.endOthers')">
      <p v-if="chosen" class="wrap-anywhere">{{ t('tokens.deleteText', { name: chosen.name }) }}</p>
      <p v-else>{{ t('tokens.endWarning') }}</p>
      <div role="alert"><p v-if="actionFailed" class="mt-3 font-bold text-accent">{{ t('error.connection') }}</p></div>
      <template #footer>
        <AppButton @click="removing = false">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :busy :disabled="busy" @click="remove">{{ chosen ? t('action.delete') : t('tokens.endOthers') }}</AppButton>
      </template>
    </AppDialog>
  </section>
</template>
