<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { useDates } from '../app/dates'
import { useLiveStore } from '../live/live'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'

// Files with what is on this server, for a move to another one.
interface Export { id: number; acting_user_id: number; export_time: number; export_type: string; export_url: string | null; failed_timestamp: number | null; pending: boolean }
const { t, locale } = useI18n()
const { formatTime } = useDates()
const live = useLiveStore()
const kind = ref('public')
const all = ref<Export[]>()
const agreed = ref(new Set<number>())
const failed = ref(false)
const busy = ref(false)
const problem = ref('')
const question = ref<number>()
const kinds = computed(() => [{ value: 'public', label: t('export.public') }, { value: 'full_with_consent', label: t('export.consent') }])
const shown = computed(() => all.value?.map((e) => ({
  id: e.id, at: new Date(e.export_time * 1000).toISOString(), by: live.people.get(e.acting_user_id) ?? '', kind: t(e.export_type === 'public' ? 'export.public' : 'export.consent'),
  // The path alone, as the server can know itself by another name.
  link: e.export_url ? new URL(e.export_url, location.href).pathname : undefined, state: e.pending ? t('export.pending') : e.failed_timestamp ? t('export.failed') : t('export.gone'),
})).reverse())
/** Goes up with each load, and with each event that makes an older answer wrong. */
let latest = 0
/** The newest load. */
let loading = 0

async function load() {
  failed.value = false
  const mine = loading = ++latest
  try {
    const [list, consents] = await Promise.all([zulip('get', '/export/realm', {}), zulip('get', '/export/realm/consents', {})])
    if (mine !== latest) return again(mine)
    all.value = list.exports as Export[]
    agreed.value = new Set(consents.export_consents!.filter((c) => c.consented).map((c) => c.user_id!))
  } catch {
    if (mine === latest) failed.value = true
    else again(mine)
  }
}
/** Asks once more if only events came in between, and not another load. */
function again(mine: number) {
  if (mine === loading) void load()
}
void load()
live.listen({
  event: (event) => {
    if (event.type === 'realm_export') {
      latest++
      all.value = event.exports as Export[]
    } else if (event.type === 'realm_export_consent') {
      latest++
      if (event.consented) agreed.value.add(event.user_id as number)
      else agreed.value.delete(event.user_id as number)
    } else if (event.type === 'realm_user' && event.op === 'update') {
      const person = event.person as { user_id: number; is_active?: boolean }
      if (person.is_active === false) {
        latest++
        agreed.value.delete(person.user_id)
      }
    }
  },
  restarted: () => void load(),
})

async function start() {
  busy.value = true
  problem.value = ''
  try {
    await zulip('post', '/export/realm', { values: { export_type: kind.value as 'public' } })
  } catch (error) {
    const said = error instanceof ZulipError ? error.message : ''
    problem.value = said.startsWith('Exceeded') ? t('export.limit') : said.includes('too large') ? t('export.tooLarge') : t('error.save')
  } finally {
    busy.value = false
  }
}
async function remove(id: number) {
  busy.value = true
  problem.value = ''
  try {
    await zulip('delete', '/export/realm/{export_id}', { path: { export_id: id } })
  } catch {
    problem.value = t('error.save')
  } finally {
    busy.value = false
    question.value = undefined
  }
}
</script>

<template>
  <div>
    <p class="mb-4">{{ t('export.about') }}</p>
    <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!all" />
    <template v-else>
      <FormField :label="t('export.kind')" :hint="t('export.told')"><SelectInput v-model="kind" :options="kinds" /></FormField>
      <p v-if="kind !== 'public'" class="mt-2">{{ t('export.agreed', { count: agreed.size.toLocaleString(locale) }) }}</p>
      <AppButton class="mt-4" variant="primary" :busy="busy" :disabled="busy" @click="start">{{ t('export.start') }}</AppButton>
      <p role="alert" class="my-2 font-bold text-accent">{{ problem }}</p>
      <ul v-if="shown?.length">
        <li v-for="e in shown" :key="e.id" class="flex flex-wrap items-center justify-between gap-2 border-t border-hair py-3 wrap-anywhere">
          <div>
            <p class="text-sm text-muted"><time :datetime="e.at">{{ formatTime(e.at) }}</time><template v-if="e.by"> · <bdi>{{ e.by }}</bdi></template></p>
            <p>{{ e.kind }}</p>
          </div>
          <div v-if="e.link" class="flex flex-wrap gap-2">
            <AppButton :href="e.link">{{ t('picture.download') }}</AppButton>
            <AppButton @click="question = e.id">{{ t('action.delete') }}</AppButton>
          </div>
          <p v-else>{{ e.state }}</p>
        </li>
      </ul>
      <EmptyState v-else quiet :title="t('export.empty')" />
    </template>
    <AppDialog v-if="question" :open="true" :title="t('export.deleteTitle')" @update:open="question = undefined">
      <p>{{ t('export.deleteText') }}</p>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :busy="busy" :disabled="busy" @click="remove(question)">{{ t('action.delete') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
