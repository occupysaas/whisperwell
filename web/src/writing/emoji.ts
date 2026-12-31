import { computed, shallowRef } from 'vue'
import { useLiveStore } from '../live/live'
import type { Reaction } from '../messages/message'

/** An emoji by its code. Some signs are only in colour with a mark after them. */
export function emojiAt(code: string) {
  const text = String.fromCodePoint(...code.split('-').map((c) => parseInt(c, 16)))
  return !code.includes('-') && !/\p{Emoji_Presentation}/u.test(text) ? `${text}\uFE0F` : text
}

/** With a `picture`, someone here added it. */
export interface Emoji { name: string; code: string; character: string; others: string[]; picture?: string }

const usualOnes = shallowRef<Emoji[]>([])
let asked: string | undefined

/** The emoji that everyone has. The browser keeps the file. */
export function useEmoji() {
  const live = useLiveStore()
  const all = computed(() => {
    const own = Object.values(live.ownEmoji).filter((e) => !e.deactivated).map((e): Emoji => ({ name: e.name, code: e.id, character: '', others: [], picture: e.source_url }))
    // One with the same name takes its place.
    const names = new Set(own.map((e) => e.name))
    return [...own, ...usualOnes.value.filter((e) => !names.has(e.name))]
  })
  async function load(address: string | undefined) {
    if (!address || asked === address) return
    asked = address
    try {
      // The server names its public address, and this page may have another one.
      const response = await fetch(new URL(address).pathname)
      const { code_to_names: names } = await response.json() as { code_to_names: Record<string, string[]> }
      usualOnes.value = Object.entries(names).map(([code, [name, ...others]]) => ({ name: name!, code, others, character: emojiAt(code) }))
    } catch {
      asked = undefined // the next time tries again
    }
  }
  return { all, load }
}

/** What a reaction looks like, also with one that is turned off by now. */
export function shown(r: Omit<Reaction, 'user_id'>, own: Record<string, { source_url: string }>): { character?: string; picture?: string } {
  if (r.reaction_type === 'unicode_emoji') return { character: emojiAt(r.emoji_code) }
  return r.reaction_type === 'realm_emoji' && own[r.emoji_code] ? { picture: own[r.emoji_code]!.source_url } : {}
}

const usual = ['+1', 'heart', 'joy', 'tada', 'smile', 'check', 'eyes', 'pray']
const key = 'whisperwell.emoji'
export function recentEmoji(): string[] {
  try {
    const recent = JSON.parse(localStorage.getItem(key) ?? '[]') as string[]
    return [...new Set([...recent, ...usual])].slice(0, 16)
  } catch {
    return usual
  }
}
export function rememberEmoji(name: string) {
  try {
    localStorage.setItem(key, JSON.stringify([...new Set([name, ...recentEmoji()])].slice(0, 16)))
  } catch {
    // Only the order.
  }
}

/** Those whose name has the text, the ones that begin with it first. */
export function findEmoji(list: readonly Emoji[], text: string, most = 20): Emoji[] {
  const wanted = text.trim().toLowerCase().replaceAll(' ', '_')
  const recent = recentEmoji()
  if (!wanted) return recent.flatMap((name) => list.find((e) => e.name === name || e.others.includes(name)) ?? []).slice(0, most)
  const rank = (e: Emoji) => {
    const names = [e.name, ...e.others]
    if (names.includes(wanted)) return 0
    if (names.some((name) => name.startsWith(wanted))) return recent.includes(e.name) ? 1 : 2
    return names.some((name) => name.includes(wanted)) ? 3 : 9
  }
  return list.map((e) => ({ e, rank: rank(e) })).filter((one) => one.rank < 9).sort((a, b) => a.rank - b.rank || a.e.name.length - b.e.name.length).slice(0, most).map((one) => one.e)
}
