import { defineStore } from 'pinia'
import { ref, watch } from 'vue'

export const themes = ['system', 'light', 'dark'] as const
export type Theme = (typeof themes)[number]
const KEY = 'whisperwell.theme'

function saved(): Theme {
  try {
    const value = localStorage.getItem(KEY)
    return themes.find((x) => x === value) ?? 'system'
  } catch {
    return 'system' // storage can be blocked
  }
}

export const useThemeStore = defineStore('theme', () => {
  const theme = ref<Theme>(saved())
  watch(
    theme,
    (value) => {
      document.documentElement.dataset.theme = value
      try {
        localStorage.setItem(KEY, value)
      } catch {
        // The choice still holds until the page closes.
      }
    },
    { immediate: true, flush: 'sync' },
  )
  return { theme }
})
