<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'
import ToggleChip from '../ui/ToggleChip.vue'
import { shown } from '../writing/emoji'
import { byEmoji, type Reaction } from './message'

// The reactions below a message. A few show who they are from, and many how many.
const props = defineProps<{ reactions: Reaction[] }>()
const emit = defineEmits<{ react: [reaction: Reaction] }>()
const { t, locale } = useI18n()
const live = useLiveStore()
const names = computed(() => props.reactions.length <= 3 && live.settings.display_emoji_reaction_users !== false)
const all = computed(() => byEmoji(props.reactions).map(({ first, people }) => {
  const who = new Intl.ListFormat(locale.value).format(people.map((id) => live.people.get(id) || t('messages.unknown')))
  const name = first.emoji_name.replaceAll('_', ' ')
  return { key: `${first.reaction_type} ${first.emoji_code}`, first, name, who, count: people.length, mine: people.includes(live.me), look: shown(first, live.ownEmoji) }
}))
</script>

<template>
  <div class="flex flex-wrap gap-1.5">
    <ToggleChip v-for="r in all" :key="r.key" :on="r.mine" :label="`${r.name}: ${r.who}`" @click="emit('react', r.first)">
      <img v-if="r.look.picture" :src="r.look.picture" alt="" class="size-5 object-contain" />
      <span v-else>{{ r.look.character ?? `:${r.name}:` }}</span>
      <bdi class="min-w-0 truncate">{{ names ? r.who : r.count }}</bdi>
    </ToggleChip>
  </div>
</template>
