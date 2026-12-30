import { computed } from 'vue'
import { createI18n } from 'vue-i18n'
import languages from './locales/languages.json'
import { pluralRule } from './plurals.mjs'

export { languages, pluralRule }
export type Locale = string

export const i18n = createI18n({
  legacy: false,
  locale: 'en',
  fallbackLocale: 'en',
  fallbackWarn: false,
  missingWarn: false,
  pluralRules: Object.fromEntries(languages.map(({ code }) => [code, pluralRule(code)])),
  messages: {} as Record<string, Record<string, string>>,
})

const files = import.meta.glob<Record<string, string>>(['./locales/??.json', './locales/??-??.json'], { import: 'default' })

export async function loadLanguage(code: string) {
  const language = languages.find((l) => l.code === code)
  if (!language) throw new RangeError(code)
  await Promise.all((language.required ? [code] : [code, 'en']).map(async (tag) => {
    if (i18n.global.availableLocales.includes(tag)) return
    const messages = await files[`./locales/${tag}.json`]!()
    i18n.global.setLocaleMessage(tag, messages)
  }))
}

export const collator = computed(() => new Intl.Collator(i18n.global.locale.value))

const search = computed(() => new Intl.Collator(i18n.global.locale.value, { usage: 'search', sensitivity: 'accent' }))
export const sameText = (a: string, b: string) => search.value.compare(a, b) === 0
export const lower = (s: string) => s.toLocaleLowerCase(i18n.global.locale.value)

export function matchLocale(wanted: readonly string[], available = languages.map((l) => l.code)): Locale {
  let deferred
  for (const tag of wanted) {
    const lower = tag.toLowerCase()
    const exact = available.find((code) => code.toLowerCase() === lower)
    if (exact) return exact
    const base = lower.split('-')[0]
    const match = available.find((code) => code.toLowerCase().split('-')[0] === (base === 'no' || base === 'nn' ? 'nb' : base))
    if (!match) continue
    if (match === 'zh-CN' && /-(tw|hk|hant)(-|$)/.test(lower)) deferred = match
    else return match
  }
  return deferred ?? 'en'
}
