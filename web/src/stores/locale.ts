import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import { i18n, languages, loadLanguage, matchLocale, type Locale } from '../i18n'

const KEY = 'whisperwell.locale'

function saved(): Locale | undefined {
  try {
    const value = localStorage.getItem(KEY)
    return languages.find((l) => l.code === value)?.code
  } catch {
    return undefined // storage can be blocked
  }
}

export const useLocaleStore = defineStore('locale', () => {
  const locale = ref<Locale>(saved() ?? matchLocale(navigator.languages))

  watch(
    locale,
    (code) => {
      i18n.global.locale.value = code
      document.documentElement.lang = code
      document.documentElement.dir = languages.find((l) => l.code === code)?.dir ?? 'ltr'
    },
    { immediate: true, flush: 'sync' },
  )

  const failed = ref(false)
  let request = 0

  async function start() {
    try {
      await loadLanguage(locale.value)
    } catch {
      await loadLanguage('en')
      locale.value = 'en'
      failed.value = true
    }
  }

  async function choose(code: Locale) {
    const id = ++request
    failed.value = false
    try {
      await loadLanguage(code)
    } catch {
      if (id === request) failed.value = true
      return
    }
    if (id !== request) return
    locale.value = code
    try {
      localStorage.setItem(KEY, code)
    } catch {
      // The choice still holds until the page closes.
    }
  }

  return { locale, choose, start, failed }
})
