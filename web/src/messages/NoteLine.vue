<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import IconButton from '../ui/IconButton.vue'
import type { View } from './addresses'
import MessageContent from './MessageContent.vue'
import { notes, notesIn } from './programs'

// What a bot says here to one person only. It isn't a message, and goes when they close it.
const props = defineProps<{ view: View }>()
const { t } = useI18n()
const live = useLiveStore()
const all = computed(() => notesIn(props.view, live.me))
const close = (id: number) => (notes.value = notes.value.filter((n) => n.id !== id))
</script>

<template>
  <div role="log" :aria-label="t('parts.onlyYou')" class="max-h-[30dvh] shrink-0 overflow-y-auto">
    <div v-for="n in all" :key="n.id" class="flex items-start gap-3 border-t border-rule bg-tag px-4 py-2 sm:px-6">
      <div class="min-w-0 grow">
        <p class="text-sm"><bdi class="font-bold">{{ live.people.get(n.bot) ?? t('messages.unknown') }}</bdi> <span class="text-muted">{{ t('parts.onlyYou') }}</span></p>
        <MessageContent :html="n.html" :me="live.me" />
      </div>
      <IconButton icon="close" :label="t('action.close')" @click="close(n.id)" />
    </div>
  </div>
</template>
