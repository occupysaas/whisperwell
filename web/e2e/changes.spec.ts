import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada, an administrator, changes and deletes messages. Noam is a member.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const id = unique()
const name = `Changes ${id}`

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

const say = async (who: APIRequestContext, topic: string, content: string) => (await call(who, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const topic = (name: string) => `/channel/${channel}?topic=${encodeURIComponent(name)}`
const row = (page: Page, id: number) => page.locator(`[data-message="${id}"]`)
async function choose(page: Page, id: number, action: string) {
  await row(page, id).hover()
  await row(page, id).getByRole('button', { name: 'Message options' }).click()
  await page.getByRole('menuitem', { name: action, exact: true }).click()
}

test('changes a message in its place', async ({ page }) => {
  for (let i = 0; i < 4; i++) await say(noam, 'Edit', 'What about lunch?\n\n\n1. Soup\n2. Salad\n3. Bread\n4. Cake')
  const sent = await say(ada, 'Edit', 'Lunch at *noon*')
  await open(page, topic('Edit'))
  await choose(page, sent, 'Edit')
  const field = page.getByRole('textbox', { name: 'Edit message' })
  await expect(field).toHaveValue('Lunch at *noon*')
  await expect(field).toBeFocused()
  await field.fill('One\nTwo\nThree\nFour\nFive')
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport({ ratio: 1 })
  await checkPage(page)

  // Escape leaves it as it was.
  await field.fill('Never mind')
  await field.press('Escape')
  await expect(field).toHaveCount(0)
  await expect(row(page, sent).locator('em')).toHaveText('noon')

  // The key goes from the empty box to the last message.
  await page.getByRole('textbox', { name: /^Message to/ }).press('ArrowUp')
  await expect(field).toBeFocused()
  await field.fill('Lunch at **one**')
  await field.press('Enter')
  await expect(row(page, sent).locator('strong')).toHaveText('one')
  await expect(row(page, sent).getByText('Edited')).toBeVisible()
  await expect(field).toHaveCount(0)

  // Another window was faster. Nothing is lost, and nothing overwritten.
  await choose(page, sent, 'Edit')
  await expect(field).toHaveValue('Lunch at **one**')
  await field.fill('Lunch at two')
  await call(ada, 'patch', `/messages/${sent}`, { content: 'Lunch at three' })
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('has changed since you opened it')
  await expect(field).toHaveValue('Lunch at two')
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(row(page, sent)).toContainText('Lunch at three')
})

test('deletes a message for everyone, after a question', async ({ page }) => {
  const [first, second] = [await say(noam, 'Delete', 'One'), await say(ada, 'Delete', 'Two')]
  await open(page, topic('Delete'))
  await choose(page, first, 'Delete')
  const dialog = page.getByRole('dialog', { name: 'Delete this message?' })
  await expect(dialog).toBeVisible()
  await checkPage(page)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(row(page, first)).toBeVisible()
  await choose(page, first, 'Delete')
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(row(page, first)).toHaveCount(0)
  await expect(dialog).toBeHidden()
  // Reading goes on at the message after it.
  await expect(row(page, second)).toBeFocused()
  // Someone else's deletion arrives by itself.
  await call(ada, 'delete', `/messages/${second}`, {})
  await expect(row(page, second)).toHaveCount(0)
})

test('reading goes on at the next message, also when the event comes right after the answer', async ({ page }) => {
  const [first, second] = [await say(noam, 'Slow', 'One'), await say(ada, 'Slow', 'Two')]
  // Slow frames let the event in between the answer and the focus.
  await page.addInitScript(() => (window.requestAnimationFrame = (use) => window.setTimeout(() => use(performance.now()), 500)))
  await open(page, topic('Slow'))
  await choose(page, first, 'Delete')
  await page.getByRole('dialog', { name: 'Delete this message?' }).getByRole('button', { name: 'Delete' }).click()
  await expect(row(page, first)).toHaveCount(0)
  await expect(row(page, second)).toBeFocused()
})

test('offers only what someone may do', async ({ page }) => {
  const sent = await say(noam, 'Allowed', 'Mine')
  await open(page, topic('Allowed'))
  await row(page, sent).hover()
  await row(page, sent).getByRole('button', { name: 'Message options' }).click()
  await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: 'Delete' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: 'Edit' })).toHaveCount(0)
})
