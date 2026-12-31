import { expect, test } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

test('someone finds a message and goes to it', async ({ page }) => {
  const id = unique()
  await open(page, '/')
  const { id: channel } = await call(page.request, 'post', '/channels/create', { name: `Garden ${id}`, subscribers: '[]' }) as { id: number }
  await call(page.request, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name: `Garden ${id}` }]) })
  const send = (content: string) => call(page.request, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Spring', content })
  await send(`Plant the ${id} tulips`)
  await send(`More about ${id}: https://example.com/bulbs`)

  await page.keyboard.press('/')
  await expect(page).toHaveURL(/\/search$/)
  const words = page.getByLabel('Words')
  await expect(words).toBeFocused()
  await checkPage(page)
  await words.fill(id)
  await words.press('Enter')
  const found = page.getByRole('main').getByRole('article')
  await expect(found).toHaveCount(2)
  await expect(found.first()).toContainText('bulbs')
  await expect(found.last().locator('.highlight')).toHaveText(id)
  await expect(words).toBeFocused()
  await checkPage(page)

  // What is chosen counts at once, and stays in the address.
  await page.getByLabel('With', { exact: true }).selectOption({ label: 'Links' })
  await expect(found).toHaveCount(1)
  await page.getByLabel('Where').selectOption({ label: `Garden ${id}` })
  await expect(page).toHaveURL(new RegExp(`in=c${channel}`))
  await page.reload()
  await expect(found).toHaveCount(1)
  await page.goBack()
  await page.goBack()
  await expect(found).toHaveCount(2)

  await found.last().getByRole('link', { name: new RegExp(`Garden ${id}`) }).click()
  await expect(page.getByRole('heading', { level: 1 })).toContainText('Spring')
  await expect(page.getByText(`Plant the ${id} tulips`)).toBeInViewport()
})

test('more follow, and a search says when it finds nothing or fails', async ({ page }) => {
  const id = unique()
  await open(page, '/')
  const { user_id: me } = await call(page.request, 'get', '/users/me', {}) as { user_id: number }
  for (let i = 1; i <= 31; i++) await call(page.request, 'post', '/messages', { type: 'direct', to: JSON.stringify([me]), content: `${id} number ${i}` })
  await open(page, `/search?q=${id}&in=direct`)
  const found = page.getByRole('main').getByRole('article')
  await expect(found).toHaveCount(30)
  await expect(found.first()).toContainText('number 31')
  await page.getByRole('button', { name: 'Show more' }).click()
  await expect(found).toHaveCount(31)
  await expect(found.last().getByRole('link')).toBeFocused()

  // The same search again finds what is new, and what is deleted goes.
  const { id: newest } = await call(page.request, 'post', '/messages', { type: 'direct', to: JSON.stringify([me]), content: `${id} number 32` }) as { id: number }
  await page.getByLabel('Words').press('Enter')
  await expect(found.first()).toContainText('number 32')
  await call(page.request, 'delete', `/messages/${newest}`, {})
  await expect(found.first()).toContainText('number 31')
  await page.getByRole('button', { name: 'Show more' }).click()
  await expect(page.getByRole('button', { name: 'Show more' })).toBeHidden()

  const words = page.getByLabel('Words')
  await words.fill(`${id}nothing`)
  await words.press('Enter')
  await expect(page.getByText('No messages found')).toBeVisible()
  await checkPage(page)
  await page.route('**/json/messages?*', (route) => route.abort())
  await words.fill(id)
  await words.press('Enter')
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible()
  await page.unroute('**/json/messages?*')
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(found).toHaveCount(30)
})

test('what someone can no longer read disappears', async ({ browser, page, baseURL }) => {
  const id = unique()
  await open(page, '/')
  const mei = await invite(page.request, baseURL!, `Mei ${id}`, `mei-${id}@example.com`)
  const { user_id } = await call(mei, 'get', '/users/me', {}) as { user_id: number }
  const { user_id: me } = await call(page.request, 'get', '/users/me', {}) as { user_id: number }
  const { id: channel } = await call(page.request, 'post', '/channels/create', { name: `Secret ${id}`, subscribers: JSON.stringify([me, user_id]), invite_only: 'true' }) as { id: number }
  await call(page.request, 'post', '/messages', { type: 'channel', to: String(channel), topic: `Plans ${id}`, content: 'Nothing here' })
  const context = await browser.newContext({ baseURL, storageState: await mei.storageState() })
  const other = await context.newPage()
  await open(other, `/search?q=${id}`)
  const found = other.getByRole('main').getByRole('article')
  await expect(found).toHaveCount(1)
  await expect(found.getByRole('link')).toContainText(`Plans ${id}`)
  await call(page.request, 'delete', '/users/me/subscriptions', { subscriptions: JSON.stringify([`Secret ${id}`]), principals: JSON.stringify([user_id]) })
  // Only the notice that they were removed is left.
  await expect(found).toContainText('removed you')
  await expect(other.getByRole('main').getByText('Nothing here')).toHaveCount(0)

  // The key works on the page itself too.
  await other.goto('/search')
  await other.getByRole('button', { name: 'Search' }).first().focus()
  await other.keyboard.press('/')
  await expect(other.getByLabel('Words')).toBeFocused()
  await context.close()
  await mei.dispose()
})
