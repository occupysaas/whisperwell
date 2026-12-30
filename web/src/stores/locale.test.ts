import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it } from 'vitest'
import { i18n, matchLocale, pluralRule } from '../i18n'
import { useLocaleStore } from './locale'

describe('matchLocale', () => {
  it.each([
    [['de-AT', 'en'], 'de'],
    [['pt-PT'], 'pt-BR'],
    [['xx', 'he-IL'], 'he'],
    [['xx'], 'en'],
    [[], 'en'],
  ])('%j gives %s', (wanted, code) => {
    expect(matchLocale(wanted)).toBe(code)
  })
})

describe('locale store', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('switches the text, language and direction, and remembers the choice', async () => {
    await useLocaleStore().choose('he')
    expect(i18n.global.t('language.label')).toBe('שפה')
    expect(document.documentElement.lang).toBe('he')
    expect(document.documentElement.dir).toBe('rtl')

    setActivePinia(createPinia())
    expect(useLocaleStore().locale).toBe('he')
  })

  it('ignores a saved language that Whisperwell does not have', () => {
    localStorage.setItem('whisperwell.locale', 'xx')
    expect(useLocaleStore().locale).toBe(matchLocale(navigator.languages))
  })
})

it('defers traditional Chinese and recognizes Norwegian', () => {
  const available = ['en', 'nb', 'zh-CN', 'pt-BR', 'pt-PT']
  expect(matchLocale(['zh-Hant-TW', 'nn'], available)).toBe('nb')
  expect(matchLocale(['zh-HK', 'no-NO'], available)).toBe('nb')
  expect(matchLocale(['zh-TW'], available)).toBe('zh-CN')
  expect(matchLocale(['zh', 'en'], available)).toBe('zh-CN')
  expect(matchLocale(['pt-PT'], available)).toBe('pt-PT')
})

it.each([
  ['pl', 'one | few | many', [2, 0, 1, 1, 2, 2, 1, 2]],
  ['sl', 'one | two | few | other', [3, 0, 1, 2, 3, 3, 3, 0]],
  ['ja', 'only', [0, 0, 0, 0, 0, 0, 0, 0]],
] as const)('chooses whole counts in %s', (code, message, expected) => {
  const forms = message.split(' | ')
  const app = createI18n({
    legacy: false, locale: code, fallbackLocale: 'en', pluralRules: { [code]: pluralRule(code), en: pluralRule('en') },
    messages: { [code]: { items: message }, en: { missing: 'one | other' } },
    missingWarn: false, fallbackWarn: false,
  })
  const t = app.global.t
  expect([0, 1, 2, 3, 5, 11, 22, 101].map((n) => t('items', n))).toEqual(expected.map((i) => forms[i]))
  expect(t('missing', 2)).toBe('other')
})

it('keeps the last choice when two loads overlap', async () => {
  setActivePinia(createPinia())
  const store = useLocaleStore()
  await Promise.all([store.choose('he'), store.choose('fr')])
  expect(document.documentElement.lang).toBe('fr')
  expect(document.documentElement.dir).toBe('ltr')
  expect(localStorage.getItem('whisperwell.locale')).toBe('fr')
})
