<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { zulip, ZulipError } from '../api/zulip'
import { useDates } from '../app/dates'
import { deletedIn, useLiveStore } from '../live/live'
import { addressOf, viewOf } from '../messages/addresses'
import type { Message } from '../messages/message'
import MessageContent from '../messages/MessageContent.vue'
import { byName } from '../navigation/inbox'
import { useNames } from '../navigation/names'
import { roles } from '../people/roles'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { people } from '../ui/sources'
import TextInput from '../ui/TextInput.vue'
import { addressFor, filtersOf, isEmpty, queryAt, type Query } from './query'

type Found = Message & { match_content?: string }
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const live = useLiveStore()
const { topicName, peopleName } = useNames()
const { formatTime } = useDates()
const atOnce = 30

// The address holds the search. The words are apart until someone sends them.
const query = computed(() => queryAt(route.query))
const words = ref('')
watch(() => query.value.words, (now) => (words.value = now), { immediate: true })
const go = (change: Partial<Query>) => router.push(addressFor({ ...query.value, words: words.value, ...change }))

const places = computed(() => [
  { value: '', label: t('search.received') },
  ...(live.role === roles.guest ? [] : [{ value: 'public', label: t('search.public') }]),
  { value: 'direct', label: t('nav.direct') },
  ...[...live.channels.values()].sort(byName).map((c) => ({ value: `c${c.id}`, label: c.name })),
])
const holding = computed(() => [{ value: '', label: t('search.anything') }, { value: 'link', label: t('search.links') }, { value: 'image', label: t('search.images') }, { value: 'attachment', label: t('search.files') }])
const person = computed(() => (query.value.from ? [{ value: query.value.from, label: peopleName([Number(query.value.from)]) }] : []))

const found = shallowRef<Found[]>([])
const status = ref<'idle' | 'loading' | 'ready' | 'refused' | 'failed'>('idle')
const oldest = ref(true)
let latest: AbortController | undefined

async function look(more = false) {
  latest?.abort()
  const mine = (latest = new AbortController())
  if (!more) found.value = []
  if (isEmpty(query.value)) return void (status.value = 'idle')
  status.value = 'loading'
  const last = found.value.at(-1)?.id
  try {
    const answer = await zulip('get', '/messages', { signal: mine.signal, values: {
      narrow: filtersOf(query.value) as never, anchor: last === undefined ? 'newest' : String(last), include_anchor: last === undefined, num_before: atOnce, num_after: 0,
      client_gravatar: false, apply_markdown: true, allow_empty_topic_name: true,
    } })
    if (mine !== latest) return
    const next = (answer.messages as unknown as Found[]).reverse()
    found.value = [...found.value, ...next]
    oldest.value = answer.found_oldest === true
    status.value = 'ready'
    // The button is gone or further down, so the first new message takes the focus.
    if (more && next[0]) {
      await nextTick()
      document.getElementById(`found-${next[0].id}`)?.focus()
    }
  } catch (e) {
    if (mine === latest) status.value = e instanceof ZulipError && e.status === 400 ? 'refused' : 'failed'
  }
}
watch([() => JSON.stringify(query.value), () => live.ready], () => { if (live.ready) void look() }, { immediate: true })
live.listen({
  restarted: () => {},
  event(e) {
    if (e.type !== 'delete_message') return
    const gone = deletedIn(e)
    found.value = found.value.filter((m) => !gone.includes(m.id))
  },
})

// A new search starts in the box for the words, instead of at the heading.
const form = useTemplateRef<HTMLFormElement>('form')
const start = () => {
  if (route.fullPath === '/search' && !form.value?.contains(document.activeElement)) form.value?.querySelector('input')?.focus()
}
onMounted(start)
watch(() => route.fullPath, start, { flush: 'post' })

const viewIn = (m: Found) => viewOf(m, live.me)
const addressIn = (m: Found) => addressOf(viewIn(m), { near: m.id, name: live.channels.get(m.stream_id ?? 0)?.name })
const when = (m: Found) => new Date(m.timestamp * 1000).toISOString()
</script>

<template>
  <div class="mx-auto max-w-3xl">
    <h1 tabindex="-1" class="mb-4 text-2xl">{{ t('search.title') }}</h1>
    <form ref="form" role="search" novalidate data-writing @submit.prevent="go({})">
      <FormRow>
        <FormField :label="t('search.words')"><TextInput v-model="words" type="search" dir="auto" /></FormField>
        <FormActions><AppButton type="submit" variant="primary">{{ t('search.title') }}</AppButton></FormActions>
      </FormRow>
      <FormRow>
        <FormField :label="t('search.where')" :hint="query.where ? undefined : t('search.receivedHint')"><SelectInput :model-value="query.where" :options="places" @update:model-value="go({ where: $event })" /></FormField>
        <FormField :label="t('search.from')"><SearchInput :model-value="query.from" :options="person" people clearable :search="people" @update:model-value="go({ from: $event })" /></FormField>
        <FormField :label="t('search.with')"><SelectInput :model-value="query.has" :options="holding" @update:model-value="go({ has: $event })" /></FormField>
      </FormRow>
    </form>
    <p role="status" class="sr-only">{{ status === 'ready' ? t('search.shown', { count: found.length }) : '' }}</p>
    <ol v-if="found.length">
      <li v-for="m in found" :key="m.id" class="border-t border-hair py-3">
        <article :aria-labelledby="`found-${m.id}`">
          <RouterLink :id="`found-${m.id}`" :to="addressIn(m)" class="inline-flex min-h-6 max-w-full flex-wrap items-center gap-x-2 font-bold hover:underline">
            <template v-if="m.stream_id !== undefined"><bdi class="wrap-anywhere">{{ live.channels.get(m.stream_id)?.name ?? m.display_recipient }}</bdi><span aria-hidden="true">›</span><bdi class="wrap-anywhere">{{ topicName(m.subject) }}</bdi></template>
            <bdi v-else class="wrap-anywhere">{{ peopleName((viewIn(m) as { people: number[] }).people) }}</bdi>
          </RouterLink>
          <p class="text-sm text-muted"><bdi>{{ live.people.get(m.sender_id) || m.sender_full_name }}</bdi> · <time :datetime="when(m)">{{ formatTime(when(m)) }}</time></p>
          <MessageContent :me="live.me" :html="m.match_content ?? m.content" class="mt-1" />
        </article>
      </li>
    </ol>
    <LoadingSpinner v-if="status === 'loading' || !live.ready" />
    <EmptyState v-else-if="status === 'refused'" :title="t('search.refused')" :text="t('search.refusedText')" />
    <EmptyState v-else-if="status === 'failed'" :title="t('error.title')" :text="t('error.text')"><AppButton @click="look(found.length > 0)">{{ t('error.retry') }}</AppButton></EmptyState>
    <EmptyState v-else-if="status === 'ready' && !found.length" quiet :title="t('search.none')" />
    <AppButton v-else-if="status === 'ready' && !oldest" class="mt-3" @click="look(true)">{{ t('search.more') }}</AppButton>
  </div>
</template>
