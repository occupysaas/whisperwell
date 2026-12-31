import { createPinia } from 'pinia'
import { createApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { i18n } from '../i18n'
import SignInPage from './SignInPage.vue'

vi.mock('../api/client', () => ({ api: { GET: vi.fn(), use: vi.fn() } }))

it('explains desktop sign-in and keeps the provider in the path', async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/sign-in', component: SignInPage }],
  })
  await router.push('/sign-in?error=oidc-desktop')
  vi.mocked(api.GET).mockResolvedValue({ data: {
    passwords: false, providers: [{ id: 'partners', name: 'Partners' }],
  } } as never)
  const root = document.createElement('div')
  const app = createApp(SignInPage)
  app.use(createPinia()).use(router).use(i18n).mount(root)
  await new Promise(resolve => setTimeout(resolve))
  expect(root.querySelector('[role="alert"]')?.textContent).toContain('inside the desktop app')
  expect(root.querySelector('a')?.getAttribute('href')).toBe('/whisperwell/1/oidc/start/partners?return=%2F')
  app.unmount()
})
