import { expect, request, test, type APIRequestContext } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada looks on while Noam writes.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const id = unique()
const name = `Typing ${id}`

test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, `Noam ${id}`, `noam-${id}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})

test('shows who is writing, and says it to others', async ({ page, browser, baseURL }) => {
  await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Plan', content: 'Hello' })
  await open(page, `/channel/${channel}?topic=Plan`)
  await expect(page.getByText('Hello', { exact: true })).toBeVisible()
  const line = page.locator('[data-typing]')
  await expect(line).toHaveText('')

  const other = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const noams = await other.newPage()
  await open(noams, `/channel/${channel}?topic=Plan`)
  const box = noams.locator('form[data-writing] textarea')
  await box.pressSequentially('Good mor')
  await expect(line).toHaveText(`Typing: Noam ${id}`)
  await checkPage(page)
  await box.fill('')
  await expect(line).toHaveText('')
  await box.pressSequentially('Good morning')
  await expect(line).toHaveText(`Typing: Noam ${id}`)
  await box.press('Enter')
  await expect(page.getByText('Good morning', { exact: true })).toBeVisible()
  await expect(line).toHaveText('')

  // Noam keeps it to themselves from now on.
  await open(noams, '/account')
  await noams.getByRole('tab', { name: 'Preferences' }).click()
  const saved = noams.waitForResponse((r) => r.url().endsWith('/json/settings') && (r.request().postData() ?? '').includes('send_stream_typing'))
  await noams.getByLabel('Show others when you are typing').uncheck()
  expect((await saved).ok()).toBe(true)
  await open(noams, `/channel/${channel}?topic=Plan`)
  let asked = 0
  noams.on('request', (r) => { if (r.url().endsWith('/json/typing')) asked++ })
  await box.pressSequentially('Quiet')
  await box.press('Enter')
  await expect(page.getByText('Quiet', { exact: true })).toBeVisible()
  expect(asked).toBe(0)
  await other.close()
})
