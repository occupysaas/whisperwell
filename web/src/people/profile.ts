import { shallowRef } from 'vue'

/** The person whose profile is shown. The page has one card for it. */
export const shownPerson = shallowRef<number>()

/** The kinds of profile fields, with Zulip's numbers. */
export const kinds = { short: 1, paragraph: 2, choice: 3, date: 4, link: 5, people: 6, account: 7, pronouns: 8 } as const

/** Something that administrators ask people to say about themselves. */
export interface ProfileField { id: number; name: string; type: number; hint: string; field_data: string; required: boolean; editable_by_user: boolean }
/** What someone said. Text also comes as safe HTML. */
export interface Said { value: string; rendered_value?: string }
/** A site where people have an account. */
export interface Site { text: string; name: string; url_pattern: string }

/** How long an answer can be. The server says the same. */
export const longest = (type: number) => (type === kinds.paragraph ? 500 : type === kinds.link ? 2048 : 50)

function read<T>(text: string, otherwise: T): T {
  try {
    return JSON.parse(text) as T
  } catch {
    return otherwise
  }
}

/** The choices of a field, in their order. */
export const choicesOf = (field: ProfileField) => Object.entries(read<Record<string, { text: string; order: string }>>(field.field_data, {}))
  .sort(([, a], [, b]) => Number(a.order) - Number(b.order)).map(([value, { text }]) => ({ value, label: text }))

/** The people that someone named. */
export const peopleOf = (said?: Said) => read<number[]>(said?.value || '[]', [])

/** Whether this is a whole address of a website. */
export function isLink(text: string) {
  try {
    const { protocol, hostname, username, password } = new URL(text)
    return /^https?:$/.test(protocol) && !!hostname && !username && !password && /^https?:\/\//i.test(text)
  } catch {
    return false
  }
}

const place = '%(username)s'
/** Whether the answer has to be a whole address, and not just a name. */
export const wantsLink = (field: ProfileField, sites: Record<string, Site>) => field.type === kinds.link || (field.type === kinds.account && patternOf(field, sites) === place)
function patternOf(field: ProfileField, sites: Record<string, Site>) {
  const { subtype = '', url_pattern: own = '' } = read<{ subtype?: string; url_pattern?: string }>(field.field_data, {})
  return subtype === 'custom' ? own : sites[subtype]?.url_pattern ?? ''
}
/** Where an answer leads, if it leads anywhere. */
export function leadsTo(field: ProfileField, value: string, sites: Record<string, Site>) {
  if (field.type !== kinds.link && field.type !== kinds.account) return undefined
  const whole = wantsLink(field, sites) ? value : patternOf(field, sites).replace(place, () => encodeURIComponent(value))
  return isLink(whole) ? whole : undefined
}
