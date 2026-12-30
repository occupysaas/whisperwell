import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, expect, it } from 'vitest'
import { useThemeStore } from './theme'

beforeEach(() => {
  localStorage.clear()
  setActivePinia(createPinia())
})

it('follows the system until a theme is chosen, then remembers it', () => {
  const store = useThemeStore()
  expect(document.documentElement.dataset.theme).toBe('system')
  store.theme = 'dark'
  expect(document.documentElement.dataset.theme).toBe('dark')

  setActivePinia(createPinia())
  expect(useThemeStore().theme).toBe('dark')
})

it('ignores a saved theme that does not exist', () => {
  localStorage.setItem('whisperwell.theme', 'purple')
  expect(useThemeStore().theme).toBe('system')
})
