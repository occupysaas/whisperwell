<script setup lang="ts">
import { ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { useLiveStore } from '../live/live'
import PersonPicture from '../people/PersonPicture.vue'
import AppButton from '../ui/AppButton.vue'
import FileButton from '../ui/FileButton.vue'

defineProps<{ name: string }>()
const mostMiB = 5
const { t } = useI18n()
const live = useLiveStore()
const choose = useTemplateRef('choose')
const busy = ref(false)
const problem = ref('')
const done = ref('')

// The picture itself comes with the event, which knows about later changes too.
async function change(work: () => Promise<unknown>, said: string) {
  busy.value = true
  problem.value = done.value = ''
  try {
    await work()
    done.value = said
  } catch (error) {
    problem.value = t(error instanceof ZulipError && error.code === 'BAD_IMAGE' ? 'picture.unreadable' : 'error.save')
  }
  busy.value = false
}
async function chosen([file]: File[]) {
  if (!file || busy.value) return
  if (file.size > mostMiB * 2 ** 20) {
    done.value = ''
    problem.value = t('compose.tooLarge', { size: mostMiB })
    return
  }
  await change(() => zulip('post', '/users/me/avatar', { values: { file: file as unknown as string } }), t('picture.saved'))
}
async function remove() {
  await change(() => zulip('delete', '/users/me/avatar', {}), t('picture.removed'))
  // The button goes away, and with it the focus.
  if (!problem.value) choose.value?.focus()
}
</script>

<template>
  <section class="min-w-0 wrap-anywhere">
    <h2 class="mb-3 text-lg">{{ t('picture.title') }}</h2>
    <div class="flex flex-wrap items-center gap-4">
      <PersonPicture :id="live.me" :name="name" class="size-20 shrink-0 text-3xl" />
      <div class="flex flex-wrap gap-2">
        <FileButton ref="choose" text accept="image/png,image/jpeg,image/gif,image/webp" :label="t('picture.choose')" :busy="busy" @files="chosen" />
        <AppButton v-if="live.pictures.has(live.me)" :disabled="busy" @click="remove">{{ t('picture.remove') }}</AppButton>
      </div>
    </div>
    <p role="status" class="mt-2">{{ done }}</p>
    <div role="alert"><p v-if="problem" class="font-bold text-accent">{{ problem }}</p></div>
  </section>
</template>
