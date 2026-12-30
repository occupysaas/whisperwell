import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada finds what Noam wrote. Other tests use the administrator at the same time, whose
// inbox would have their messages too.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
let adaId: number
let noamId: number
const id = unique()
const name = `Garden ${id}`
const noamName = `Noam ${id}`

const send = async (topic: string, content = 'Hello') => (await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const direct = async (content: string) => (await call(noam, 'post', '/messages', { type: 'direct', to: JSON.stringify([adaId]), content })).id as number
const readAll = () => call(ada, 'post', '/mark_all_as_read', {})
const main = (page: Page) => page.getByRole('main')
const side = (page: Page) => page.getByRole('navigation')
const link = (where: ReturnType<typeof main>, text: string) => where.getByRole('link').filter({ hasText: text })

test.describe.configure({ mode: 'serial' })
test.beforeAll(async ({ baseURL }) => {
  const admin = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  ada = await invite(admin, baseURL!, `Ada ${id}`, `ada-${id}@example.com`)
  noam = await invite(admin, baseURL!, noamName, `noam-${id}@example.com`)
  await admin.dispose()
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
  adaId = (await call(ada, 'get', '/users/me', {})).user_id as number
  noamId = (await call(noam, 'get', '/users/me', {})).user_id as number
})
test.beforeEach(async ({ context }) => {
  await context.addCookies((await ada.storageState()).cookies)
  await readAll()
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})

test('what is unread comes to the inbox, and leaves it everywhere once it was read', async ({ page, context }) => {
  await open(page, '/')
  await expect(page.getByText('You have read everything')).toBeVisible()
  await expect(page.getByText('Unknown person')).toHaveCount(0)
  await send('Roses')
  await send('Roses')
  await send('Tulips')
  await direct('Psst')
  await expect(link(main(page), 'Roses')).toContainText('2')
  await expect(link(main(page), 'Tulips')).toContainText('1')
  await expect(link(main(page), noamName)).toContainText('1')
  await expect(link(side(page), 'Inbox')).toContainText('4')
  await expect(link(side(page), name)).toContainText('3')
  await checkPage(page)

  // Reading in another tab.
  const other = await context.newPage()
  await other.goto('/')
  await link(main(other), 'Roses').click()
  await expect(other.getByRole('heading', { level: 1, name: 'Roses' })).toBeVisible()
  await expect(link(main(page), 'Roses')).toHaveCount(0)
  await expect(link(side(page), 'Inbox')).toContainText('2')
  await other.close()

  await main(page).getByRole('listitem').filter({ hasText: 'Tulips' }).getByRole('button', { name: 'Mark as read' }).click()
  await expect(link(main(page), 'Tulips')).toHaveCount(0)
  await main(page).getByRole('listitem').filter({ hasText: noamName }).getByRole('button', { name: 'Mark as read' }).click()
  await expect(page.getByText('You have read everything')).toBeVisible()
  await expect(link(side(page), 'Inbox')).not.toContainText(/\d/)
})

test('marks an unnamed topic as read, and not its whole channel', async ({ page }) => {
  await send('')
  await send('Roses')
  await open(page, '/')
  await main(page).getByRole('button', { name: `Mark as read: ${name}, General chat` }).click()
  await expect(link(main(page), 'General chat')).toHaveCount(0)
  await expect(link(main(page), 'Roses')).toBeVisible()
})

test('a muted topic is neither in the inbox nor counted', async ({ page }) => {
  await send('Weeds')
  await open(page, `/channel/${channel}?topic=Weeds`)
  await page.getByRole('button', { name: 'Follow or mute' }).click()
  await expect(page.getByRole('menuitemradio', { name: 'Default' })).toHaveAttribute('aria-checked', 'true')
  await page.getByRole('menuitemradio', { name: 'Mute' }).click()
  await page.getByRole('button', { name: 'Follow or mute' }).click()
  await expect(page.getByRole('menuitemradio', { name: 'Mute' })).toHaveAttribute('aria-checked', 'true')
  await page.keyboard.press('Escape')
  await link(side(page), 'Inbox').click()
  await expect(page.getByText('You have read everything')).toBeVisible()
  await send('Weeds')
  await send('Herbs')
  await expect(link(main(page), 'Herbs')).toBeVisible()
  await expect(link(main(page), 'Weeds')).toHaveCount(0)
  await expect(link(side(page), 'Inbox')).toContainText('1')
})

test('an open channel shows its newest topics, and all on request', async ({ page }) => {
  for (let i = 0; i < 9; i++) await send(`Bed ${i}`)
  await readAll()
  await open(page, `/channel/${channel}`)
  const topics = side(page).getByRole('list', { name: `Topics in ${name}` })
  await expect(topics.getByRole('link')).toHaveText([8, 7, 6, 5, 4, 3].map((i) => `Bed ${i}`))
  await topics.getByRole('button', { name: 'Show all' }).click()
  await expect(link(topics, 'Weeds')).toBeVisible()
  await topics.getByRole('button', { name: 'Show fewer' }).click()
  await expect(topics.getByRole('link')).toHaveCount(6)
  await send('Bed 0')
  await expect(topics.getByRole('link').first()).toContainText('Bed 0')
})

test('goes to a channel, a topic or a person by a few letters', async ({ page }) => {
  await send('Bed 7')
  await send('Bed 8')
  await open(page, `/channel/${channel}`)
  await expect(side(page).getByRole('link', { name: 'Bed 8' })).toBeVisible()
  const dialog = page.getByRole('dialog', { name: 'Go to a conversation' })
  const go = async (text: string, option: string) => {
    await page.keyboard.press('Control+k')
    await dialog.getByRole('combobox').fill(text)
    await expect(dialog.getByRole('option').first()).toContainText(option)
    await page.keyboard.press('Enter')
    await expect(dialog).toBeHidden()
  }
  await go('bed 7', 'Bed 7')
  await expect(page).toHaveURL(/topic=Bed\+7/)
  await go(`gar ${id}`, name)
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await go(`noam ${id}`, noamName)
  await expect(page).toHaveURL(`/direct/${noamId}`)

  await side(page).getByRole('button', { name: 'Go to a conversation' }).click()
  await dialog.getByRole('combobox').fill('zzzz')
  await expect(dialog.getByText('Nothing found')).toBeVisible()
  await checkPage(page)
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
})

for (const [locale, theme, width] of [['en', 'light', 1280], ['he', 'dark', 1280], ['de', 'light', 390]] as const) {
  test(`fits and is accessible in ${locale}, ${theme}, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await send('Roses')
    await direct('Psst')
    await open(page, '/', locale, theme)
    await expect(link(main(page), 'Roses')).toBeVisible()
    await checkPage(page)
    await open(page, `/channel/${channel}?topic=Roses`, locale, theme)
    if (width < 1000) await page.locator('header button').first().click()
    await expect(link(side(page).last(), 'Roses')).toBeVisible()
    await checkPage(page)
  })
}
