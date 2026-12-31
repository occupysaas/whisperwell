import type { LocationQuery } from 'vue-router'

export const kinds = ['link', 'image', 'attachment'] as const
/** What someone looks for. `where` is empty, public, direct, or c and a channel's number. */
export interface Query { words: string; where: string; from: string; has: string }

const one = (value: LocationQuery[string] | undefined) => (Array.isArray(value) ? value[0] : value) ?? ''

export function queryAt(query: LocationQuery): Query {
  const [where, from, has] = [one(query.in), one(query.from), one(query.has)]
  return {
    words: one(query.q).trim(),
    where: /^(public|direct|c\d{1,15})$/.test(where) ? where : '',
    from: /^\d{1,15}$/.test(from) ? from : '',
    has: (kinds as readonly string[]).includes(has) ? has : '',
  }
}

/** The address of a search, without what is empty. */
export const addressFor = ({ words, where, from, has }: Query) => ({
  path: '/search',
  query: Object.fromEntries(Object.entries({ q: words.trim(), in: where, from, has }).filter(([, value]) => value)),
})

/** Where alone would list everything, which isn't a search. */
export const isEmpty = (q: Query) => !q.words && !q.from && !q.has

/** The parts of a topic that the server marked. It sends text with <span class="highlight">. */
export const partsOf = (html: string) =>
  [...new DOMParser().parseFromString(html, 'text/html').body.childNodes].map((n) => ({ text: n.textContent ?? '', hit: n instanceof Element }))

export function filtersOf({ words, where, from, has }: Query) {
  const filters: { operator: string; operand: string | number }[] = []
  if (where === 'public') filters.push({ operator: 'channels', operand: 'public' })
  else if (where === 'direct') filters.push({ operator: 'is', operand: 'dm' })
  else if (where) filters.push({ operator: 'channel', operand: Number(where.slice(1)) })
  if (from) filters.push({ operator: 'sender', operand: Number(from) })
  if (has) filters.push({ operator: 'has', operand: has })
  if (words) filters.push({ operator: 'search', operand: words })
  return filters
}
