import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Noam writes on a computer and on a phone.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const id = unique()
const name = `Drafts ${id}`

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
const saved = async () => ((await call(noam, 'get', '/drafts', {})).drafts as { content: string; topic: string }[]).map((d) => `${d.topic}: ${d.content}`)

test('goes on with a draft on another device', async ({ browser, baseURL }) => {
  const topic = `/channel/${channel}?topic=Plan`
  const session = await noam.storageState()
  const [computer, phone] = await Promise.all([1, 2].map(async () => (await browser.newContext({ baseURL, storageState: session })).newPage())) as [Page, Page]
  const box = (page: Page) => page.locator('form[data-writing] textarea')
  await open(computer, topic)
  await box(computer).fill('Bring')
  await expect.poll(saved).toEqual(['Plan: Bring'])

  // It's there on the phone, also after the phone was away.
  await open(phone, topic)
  await expect(box(phone)).toHaveValue('Bring')
  await box(phone).press('End')
  await box(phone).pressSequentially(' biscuits ')
  await expect(box(computer)).toHaveValue(/^Bring biscuits/)
  await expect(box(phone)).toHaveValue('Bring biscuits ')

  // A closed page has sent its last change.
  await box(computer).fill('Bring tea')
  await computer.waitForTimeout(400)
  await computer.goto('about:blank')
  await expect(box(phone)).toHaveValue('Bring tea')

  // Sending it empties the other box.
  await open(computer, topic)
  await expect(box(computer)).toHaveValue('Bring tea')
  await box(phone).press('Enter')
  await expect(phone.locator('[data-message]').getByText('Bring tea')).toBeVisible()
  await expect(box(computer)).toHaveValue('')
  await expect.poll(saved).toEqual([])

  // Turned off, it stays in one browser.
  const preferences = async () => {
    await open(phone, '/account')
    await phone.getByRole('tab', { name: 'Preferences' }).click()
  }
  await preferences()
  const all = phone.getByRole('checkbox', { name: 'Show what I began to write on all my devices' })
  await expect(all).toBeChecked()
  await all.uncheck()
  await checkPage(phone)
  let asked = 0
  computer.on('request', (r) => { if (r.url().includes('/json/drafts')) asked++ })
  await box(computer).fill('Only here')
  await computer.waitForTimeout(3000)
  expect(asked).toBe(0)
  await open(phone, topic)
  await expect(box(phone)).toHaveValue('')
  await computer.reload()
  await expect(box(computer)).toHaveValue('Only here')

  // Turned on again, it goes to the other one.
  await preferences()
  await all.check()
  await expect.poll(saved).toEqual(['Plan: Only here'])
  await open(phone, topic)
  await expect(box(phone)).toHaveValue('Only here')
  await Promise.all([computer, phone].map((page) => page.context().close()))
})
