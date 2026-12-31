import { createPinia } from 'pinia'
import { createApp, h } from 'vue'
import { expect, it, vi } from 'vitest'
import { i18n } from '../i18n'
import MessageContent from './MessageContent.vue'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

it('enhances server HTML and opens a message in the app', () => {
  const html = `<span data-user-id="7">Me</span><span class="emoji emoji-1f604"></span>
    <time datetime="2026-01-01T00:00:00Z"></time>
    <div class="spoiler-header"></div><div class="spoiler-content" aria-hidden="true">Answer</div>
    <a href="/#narrow/channel/1/topic/Tea/near/2">Tea</a>`
  const root = document.createElement('div')
  const app = createApp(() => h(MessageContent, { html, me: 7 }))
  app.use(createPinia()).use(i18n).mount(root)
  expect(root.querySelector('.mine')?.textContent).toBe('Me')
  expect(root.querySelector('.emoji')?.textContent).toBe('😄')
  expect(root.querySelector('time')?.textContent).toBeTruthy()
  const button = root.querySelector('button')!
  button.click()
  expect(button.getAttribute('aria-expanded')).toBe('true')
  button.click()
  expect(root.querySelector('.spoiler-content')?.getAttribute('aria-hidden')).toBe('true')
  root.querySelector('a')!.click()
  expect(push).toHaveBeenCalledWith('/channel/1?topic=Tea&near=2')
  app.unmount()
})
