import { computed, ref, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Schemas } from '../api/client'
import { collator, lower } from '../i18n'
import { useLiveStore } from '../live/live'
import { byName } from '../navigation/inbox'
import { allows, groupName, useful, type Value } from '../people/groups'
import type { Edit } from './edit'
import { findEmoji, rememberEmoji, useEmoji } from './emoji'
import { personText, placeText, tokenAt } from './suggest'

interface Option { key: string; name: string; sign?: string; picture?: string; about?: string; put: string }
/** Names that begin with the text come first, then words in them, then the rest. */
function best<T>(list: T[], name: (one: T) => string, query: string) {
  const wanted = lower(query.trim())
  const rank = (one: T) => {
    const at = lower(name(one)).indexOf(wanted)
    return at < 0 ? 9 : at === 0 ? 0 : /\s/.test(lower(name(one))[at - 1]!) ? 1 : 2
  }
  return list.map((one) => ({ one, rank: rank(one) })).filter((r) => r.rank < 9).sort((a, b) => a.rank - b.rank).map((r) => r.one)
}

/** People, groups, channels, topics, emoji and, for a new message, commands of bots for what someone writes at the cursor. */
export function useSuggestions(text: Ref<string>, area: Readonly<Ref<{ apply: (edit: Edit) => void } | null>>, inChannel: () => boolean, isNew = false) {
  const { t } = useI18n()
  const live = useLiveStore()
  const emoji = useEmoji()
  const cursor = ref(-1)
  const dismissed = ref<number>()
  const token = computed(() => (cursor.value < 0 ? undefined : tokenAt(text.value, cursor.value)))
  watch(() => token.value?.from, () => (dismissed.value = undefined))
  watch(() => live.limits.emoji, (address) => void emoji.load(address), { immediate: true })
  const channelNamed = (name: string) => [...live.channels.values()].find((c) => c.name === name) ?? [...live.channels.values()].find((c) => lower(c.name) === lower(name))
  watch(() => (token.value?.kind === 'topic' ? channelNamed(token.value.channel)?.id : undefined), (id) => id && live.loadTopics(id).catch(() => {}))
  const commands = ref<Schemas['BotCommand'][]>([])
  watch(() => isNew && inChannel() && token.value?.kind === 'command', async (asks) => {
    if (asks) commands.value = (await api.GET('/whisperwell/1/commands').catch(() => undefined))?.data?.commands ?? commands.value
  })
  const counts = computed(() => {
    const all = new Map<string, number>()
    for (const name of live.people.values()) all.set(lower(name), (all.get(lower(name)) ?? 0) + 1)
    return all
  })
  const suggestions = computed((): Option[] => {
    const now = token.value
    if (!now || now.from === dismissed.value) return []
    if (now.kind === 'emoji') return findEmoji(emoji.all.value, now.query, 8).map((e) => ({ key: e.name, name: e.name.replaceAll('_', ' '), sign: e.character, picture: e.picture, put: `:${e.name}: ` }))
    if (now.kind === 'command') {
      const query = lower(now.query)
      // One that is there already is complete, and Enter sends it.
      if (!isNew || !inChannel() || commands.value.some((c) => c.command === query)) return []
      return commands.value.filter((c) => c.command.startsWith(query)).slice(0, 8).map((c) => ({ key: c.command, name: c.command, sign: '/', about: live.people.get(c.bot), put: `/${c.command} ` }))
    }
    if (now.kind === 'channel') {
      const list = [...live.channels.values()].filter((c) => !c.archived).sort((a, b) => Number(b.subscribed) - Number(a.subscribed) || byName(a, b))
      return best(list, (c) => c.name, now.query).slice(0, 8).map((c) => ({ key: String(c.id), name: c.name, sign: '#', put: `${placeText(c.id, c.name)} ` }))
    }
    if (now.kind === 'topic') {
      const at = channelNamed(now.channel)
      if (!at) return []
      const list = [...live.topics.get(at.id)?.values() ?? []].sort((a, b) => b.last - a.last)
      const name = (one: { name: string }) => one.name || t('messages.noTopic')
      return best(list, name, now.query).slice(0, 8).map((one) => ({ key: one.name, name: name(one), sign: '>', about: at.name, put: `${placeText(at.id, at.name, one.name)} ` }))
    }
    const silent = now.silent ? '_' : ''
    const everyone: Option[] = now.silent ? [] : [
      { key: '*all', name: 'all', about: t('compose.all'), put: '@**all** ' },
      ...(inChannel() ? [{ key: '*topic', name: 'topic', about: t('compose.inTopic'), put: '@**topic** ' }] : []),
    ]
    const people = [...live.active].map((id) => ({ id, name: live.people.get(id) ?? '' })).filter((p) => p.name).sort((a, b) => collator.value.compare(a.name, b.name))
    const groups = live.groups.filter((g) => !g.deactivated && !/[*\n]/.test(g.name) && useful(g) && (now.silent || allows(live.groups, (g as unknown as { can_mention_group?: Value }).can_mention_group ?? g.id, live.me)))
    return best<Option>([
      ...people.map((p) => ({ key: String(p.id), name: p.name, sign: '@', put: `${personText(p.name, p.id, counts.value.get(lower(p.name)) === 1, now.silent)} ` })),
      ...everyone,
      ...groups.map((g) => ({ key: `g${g.id}`, name: groupName(g, t), sign: '@', about: t('compose.group'), put: `@${silent}*${g.name}* ` })),
    ], (o) => o.name, now.query).slice(0, 8)
  })
  function pick(option: Option) {
    const now = token.value!
    if (now.kind === 'emoji') rememberEmoji(option.key)
    const end = now.from + option.put.length
    // A space that is there already is enough.
    const to = text.value[cursor.value] === ' ' ? cursor.value + 1 : cursor.value
    area.value?.apply({ from: now.from, to, text: option.put, start: end, end })
  }
  return { cursor, dismissed, token, suggestions, pick }
}
