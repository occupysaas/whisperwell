<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { focusError } from '../app/focus'
import ManagedBy from '../people/ManagedBy.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import AppPager from '../ui/AppPager.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SearchInput from '../ui/SearchInput.vue'
import { people } from '../ui/sources'

// Who is in a group, and adding and removing them.
const props = defineProps<{ group: Schemas['ManagedGroup']; provider: string }>()
const emit = defineEmits<{ changed: [] }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const size = 25
const start = ref(0)
const page = ref<Schemas['PeoplePage']>()
const status = ref<'loading' | 'ready' | 'missing' | 'failed'>('loading')
const person = ref('')
const name = ref('')
const busy = ref<number>()
const error = ref('')
const message = ref('')
let latest = 0

async function load() {
  const mine = ++latest
  status.value = 'loading'
  try {
    const { data, response } = await api.GET('/whisperwell/1/group/{groupId}/member', {
      params: { path: { groupId: props.group.groupId }, query: { startAt: start.value, maxResults: size } },
    })
    if (mine !== latest) return
    // The last person on a page can be gone.
    if (data && !data.values.length && start.value) return void (start.value = Math.max(0, start.value - size))
    page.value = data
    status.value = data ? 'ready' : response.status === 404 ? 'missing' : 'failed'
  } catch {
    if (mine === latest) status.value = 'failed'
  }
}
watch(start, load)
watch(open, (shown) => {
  if (!shown) return
  person.value = error.value = message.value = ''
  if (start.value) start.value = 0
  else void load()
}, { immediate: true })

async function change(userId: number, who: string, add: boolean) {
  if (busy.value !== undefined) return
  error.value = message.value = ''
  if (!userId) {
    error.value = 'groups.choose'
    return focusError('#group-person')
  }
  busy.value = add ? 0 : userId
  const at = '/whisperwell/1/group/{groupId}/member/{userId}'
  const params = { path: { groupId: props.group.groupId, userId } }
  try {
    const { response } = add ? await api.PUT(at, { params }) : await api.DELETE(at, { params })
    // Someone else may have removed the person already.
    if (response.ok || (!add && response.status === 404)) {
      message.value = t(add ? 'groups.added' : 'groups.removed', { name: who })
      person.value = ''
      await load()
      emit('changed')
    } else error.value = 'error.save'
  } catch {
    error.value = 'error.save'
  } finally {
    busy.value = undefined
  }
}
</script>

<template>
  <AppDialog v-model:open="open" wide :title="group.name" :dirty="!!person">
    <template #title><bdi class="tracking-normal normal-case">{{ group.name }}</bdi></template>
    <p v-if="group.builtIn" class="mb-4">{{ t('groups.builtIn') }}</p>
    <div v-else-if="group.managed" class="mb-4 wrap-anywhere">
      <ManagedBy class="font-bold" :provider="provider" />
      <p>{{ t('groups.managedText') }}</p>
    </div>
    <form v-else id="group-person" novalidate @submit.prevent="change(Number(person), name, true)">
      <FormRow>
        <FormField :label="t('field.person')" :error="error === 'groups.choose' ? t(error) : ''">
          <SearchInput v-model="person" people clearable :search="people" @choose="name = $event.name ?? ''" />
        </FormField>
        <FormActions><AppButton type="submit" variant="primary" :busy="busy === 0">{{ t('groups.addPerson') }}</AppButton></FormActions>
      </FormRow>
    </form>
    <p role="status" class="font-bold wrap-anywhere">{{ message }}</p>
    <p role="alert" class="font-bold text-accent">{{ error && error !== 'groups.choose' ? t(error) : '' }}</p>
    <EmptyState v-if="status === 'missing'" :title="t('groups.missing')" />
    <EmptyState v-else-if="status === 'failed'" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="status === 'loading' || !page" />
    <EmptyState v-else-if="!page.values.length" quiet :title="t('groups.empty')" />
    <ul v-else>
      <li v-for="{ user } in page.values" :key="user.userId" class="flex flex-wrap items-center gap-2 border-t border-hair py-2 wrap-anywhere">
        <p class="min-w-0 grow"><bdi :id="`member-${user.userId}`">{{ user.displayName }}</bdi> · <bdi>{{ user.emailAddress }}</bdi><template v-if="!user.active"> · {{ t('people.inactive') }}</template></p>
        <AppButton v-if="!group.builtIn && !group.managed" :busy="busy === user.userId" :aria-describedby="`member-${user.userId}`" @click="change(user.userId, user.displayName, false)">{{ t('groups.removePerson') }}</AppButton>
      </li>
    </ul>
    <AppPager v-if="page && status === 'ready'" v-model:start="start" :total="page.total" :size="size" />
  </AppDialog>
</template>
