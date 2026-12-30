import { computed } from 'vue'
import { collator } from '../i18n'
import { useLiveStore, type Channel } from '../live/live'
import type { Unread } from '../live/unread'

const byNewest = (a: Unread, b: Unread) => b.newest - a.newest
export const byName = (a: Channel, b: Channel) => Number(b.pinned) - Number(a.pinned) || Number(a.muted) - Number(b.muted) || collator.value.compare(a.name, b.name)

/** What is unread and not muted: conversations, and topics by channel. */
export function useInbox() {
  const live = useLiveStore()
  const loud = computed(() => [...live.unread.places.values()].filter(({ view }) => view.kind === 'direct' || !live.isMuted(view.channel, view.topic!)).sort(byNewest))
  const direct = computed(() => loud.value.filter((u) => u.view.kind === 'direct'))
  const channels = computed(() => {
    const topics = new Map<number, Unread[]>()
    for (const u of loud.value) {
      if (u.view.kind !== 'channel') continue
      const known = topics.get(u.view.channel)
      if (known) known.push(u)
      else topics.set(u.view.channel, [u])
    }
    return [...topics].flatMap(([id, unread]) => {
      const channel = live.channels.get(id)
      return channel ? [{ channel, topics: unread, count: unread.reduce((n, u) => n + u.ids.size, 0) }] : []
    }).sort((a, b) => byName(a.channel, b.channel))
  })
  const total = computed(() => loud.value.reduce((n, u) => n + u.ids.size, 0))
  const countOf = computed(() => new Map(channels.value.map((c) => [c.channel.id, c.count])))
  return { direct, channels, total, countOf }
}
