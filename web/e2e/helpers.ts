import AxeBuilder from '@axe-core/playwright'
import { expect, request, type APIRequestContext, type Page } from '@playwright/test'
import { misaligned } from './alignment'
import { password } from './setup'

/** Opens a page with a language and theme already chosen. */
export async function open(page: Page, path: string, locale = 'en', theme = 'light') {
  await page.addInitScript(([l, t]) => {
    localStorage.setItem('whisperwell.locale', l!)
    localStorage.setItem('whisperwell.theme', t!)
  }, [locale, theme])
  await page.goto(path)
  await page.locator('h1').first().waitFor({ state: 'attached' })
  await page.evaluate(() => document.fonts.ready)
}

/** Checks the page or open dialog after its contents have loaded. */
export async function checkPage(page: Page) {
  await expect(page.locator('.animate-spin:visible')).toHaveCount(0)
  expect(await misaligned(page)).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}

export const unique = () => Math.random().toString(36).slice(2, 10)

/** Invites someone as an administrator, accepts in their place, and gives their session. */
export async function invite(admin: APIRequestContext, baseURL: string, name: string, email: string) {
  const asked = await admin.post('/json/invites', { form: { invitee_emails: email, stream_ids: '[]' } })
  expect(await asked.json()).toMatchObject({ result: 'success' })
  const { invites } = await (await admin.get('/json/invites')).json() as { invites: { id: number; email?: string }[] }
  const made = await admin.post(`/whisperwell/1/invitation/${invites.find((i) => i.email === email)!.id}/link`)
  const { token } = await made.json() as { token: string }
  // Without the administrator's session, which joining would replace.
  const other = await request.newContext({ baseURL, storageState: { cookies: [], origins: [] } })
  expect((await other.post('/whisperwell/1/join', { data: { token, name, password } })).status()).toBe(204)
  return other
}

export async function join(page: Page, name: string, email: string) {
  await (await invite(page.request, new URL(page.url()).origin, name, email)).dispose()
}

/** Calls Zulip's API with a session. */
export async function call(who: APIRequestContext, method: 'get' | 'post' | 'patch' | 'delete', path: string, values: Record<string, string>) {
  const answer = await (await who[method](`/json${path}`, method === 'get' ? { params: values } : { form: values })).json() as Record<string, unknown>
  expect(answer, path).toMatchObject({ result: 'success' })
  return answer
}
