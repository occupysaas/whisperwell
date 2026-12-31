<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api/client'
import { useDates } from '../app/dates'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { people } from '../ui/sources'
import { actionName, kinds, linesOf, unusual, type Entry } from './history'

// What administrators changed, from the newest on.
const { t, locale } = useI18n()
const { formatTime } = useDates()
const kind = ref('')
const person = ref('')
const entries = ref<Entry[]>()
const more = ref(false)
const failed = ref(false)
const busy = ref(false)
const list = useTemplateRef<HTMLElement>('list')
const options = computed(() => [{ value: '', label: t('people.all') }, ...Object.entries(kinds).map(([value, label]) => ({ value, label: t(label) }))])
const shown = computed(() => entries.value?.map((e) => ({
  ...e, time: formatTime(e.created), about: e.kind === 'other' ? '' : t(kinds[e.kind]), did: t(actionName(e.action)), code: unusual(e.type), lines: linesOf(e, t, locale.value),
})))
let latest = 0

async function load(older = false) {
  const mine = ++latest
  failed.value = false
  busy.value = true
  if (!older) entries.value = undefined
  try {
    const { data } = await api.GET('/whisperwell/1/history', { params: { query: {
      kind: (kind.value || undefined) as keyof typeof kinds | undefined, person: Number(person.value) || undefined, before: older ? entries.value?.at(-1)?.id : undefined,
    } } })
    if (mine !== latest) return
    if (!data) throw new Error()
    entries.value = [...entries.value ?? [], ...data.entries]
    more.value = data.more
    if (older) {
      // To the first of the new ones, as the button goes away with the last.
      const first = entries.value.length - data.entries.length
      await nextTick()
      ;(list.value?.children[first] as HTMLElement | undefined)?.focus()
    }
  } catch {
    if (mine === latest) failed.value = true
  } finally {
    if (mine === latest) busy.value = false
  }
}
watch([kind, person], () => load(), { immediate: true })
</script>

<template>
  <div>
    <p class="mb-4">{{ t('history.about') }}</p>
    <FormRow>
      <FormField :label="t('history.what')"><SelectInput v-model="kind" :options="options" /></FormField>
      <FormField :label="t('history.who')"><SearchInput v-model="person" people clearable :search="people" /></FormField>
    </FormRow>
    <ul v-if="shown?.length" ref="list">
      <li v-for="e in shown" :key="e.id" tabindex="-1" class="border-t border-hair py-3 wrap-anywhere">
        <p class="text-sm text-muted"><time :datetime="e.created">{{ e.time }}</time> · <bdi>{{ e.actorName || t('history.server') }}</bdi></p>
        <p><span v-if="e.about">{{ e.about }} · </span>{{ e.did }}<code v-if="e.code"> ({{ e.code }})</code><template v-if="e.objectName"> · <bdi class="font-bold">{{ e.objectName }}</bdi></template></p>
        <ul v-if="e.lines.length" class="ps-4">
          <li v-for="(line, i) in e.lines" :key="i">
            {{ line.label }}<code v-if="line.code"> ({{ line.code }})</code>
            <p v-if="line.before !== undefined" class="ps-4 text-muted">{{ t('history.before') }} <bdi>{{ line.before }}</bdi></p>
            <p v-if="line.after !== undefined" class="ps-4"><template v-if="line.before !== undefined">{{ t('history.after') + ' ' }}</template><bdi>{{ line.after }}</bdi></p>
          </li>
        </ul>
      </li>
    </ul>
    <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load(!!entries)">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="busy && !entries" />
    <EmptyState v-else-if="!entries?.length" quiet :title="t('history.empty')" />
    <AppButton v-else-if="more" :busy="busy" @click="busy || load(true)">{{ t('search.more') }}</AppButton>
  </div>
</template>
