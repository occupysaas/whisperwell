import { expect, request, test, type APIRequestContext } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Noam plans messages in a topic, so that Ada's other tests don't see them.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const id = unique()
const name = `Later ${id}`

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

test('sends a message later, changes it, sends it now and deletes one', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const page = await context.newPage()
  const topic = `/channel/${channel}?topic=Plan`
  await open(page, topic)
  const box = page.locator('form[data-writing]')
  const text = box.locator('textarea')
  const clock = box.getByRole('button', { name: 'Send later' })
  const dialog = page.getByRole('dialog')

  // Without a text there is only the way to the page.
  await clock.click()
  await expect(page.getByRole('menuitem')).toHaveText(['Scheduled messages'])
  await page.keyboard.press('Escape')

  // One of the usual times.
  await text.fill('Good **morning**')
  await clock.click()
  await checkPage(page)
  await page.getByRole('menuitem', { name: /9:00/ }).first().click()
  await expect(box.getByRole('status').last()).toContainText('Scheduled: ')
  await expect(text).toHaveValue('')
  await expect(text).toBeFocused()
  await checkPage(page)

  // A time of one's own, which has to be in the future.
  await text.fill('To delete')
  await clock.click()
  await page.getByRole('menuitem', { name: 'Other time…' }).click()
  await dialog.getByLabel('Date').fill('2020-01-01')
  await dialog.getByRole('button', { name: 'Send later' }).click()
  await expect(dialog.getByText('Choose a time in the future.')).toBeVisible()
  await checkPage(page)
  await dialog.getByLabel('Date').fill('2099-05-06')
  await dialog.getByLabel('Time').fill('07:08')
  await dialog.getByRole('button', { name: 'Send later' }).click()
  await expect(dialog).toBeHidden()
  await expect(text).toHaveValue('')

  // The answer gets lost, but the message is there, once.
  await page.route('**/json/scheduled_messages', async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    await route.fetch()
    await route.abort()
  })
  await text.fill('Unsure')
  await clock.click()
  await page.getByRole('menuitem', { name: /9:00/ }).first().click()
  await expect(text).toHaveValue('')
  await expect(box.getByRole('status').last()).toContainText('Scheduled: ')
  await page.unroute('**/json/scheduled_messages')
  const { scheduled_messages: all } = await call(noam, 'get', '/scheduled_messages', {}) as unknown as { scheduled_messages: { content: string; scheduled_message_id: number }[] }
  const unsure = all.filter((m) => m.content === 'Unsure')
  expect(unsure).toHaveLength(1)
  await call(noam, 'delete', `/scheduled_messages/${unsure[0]!.scheduled_message_id}`, {})

  await box.getByRole('status').last().getByRole('link').click()
  await expect(page).toHaveURL(/\/scheduled$/)
  const items = page.locator('main li')
  await expect(items).toHaveCount(2)
  await expect(items.nth(0).locator('strong')).toHaveText('morning')
  await expect(items.nth(1)).toContainText('May 6, 2099')
  await expect(page.locator('main').getByText('Scheduled messages')).toBeVisible()
  await checkPage(page)

  // Change the text, and nothing else.
  const planned = await items.nth(0).locator('p').first().textContent()
  await items.nth(0).getByRole('button', { name: /^Edit/ }).click()
  await dialog.getByLabel('Message').fill('Good evening')
  await checkPage(page)
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(items.nth(0)).toContainText('Good evening')
  await expect(items.nth(0).locator('p').first()).toHaveText(planned!)

  await items.nth(1).getByRole('button', { name: /^Delete/ }).click()
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(items).toHaveCount(1)
  await expect(page.locator('h1').last()).toBeFocused()

  // Now. What was begun in the box stays there.
  await open(page, topic)
  await text.fill('Something else')
  await page.getByRole('link', { name: 'Scheduled messages' }).click()
  await items.getByRole('button', { name: /^Send now/ }).click()
  await expect(page).toHaveURL(/topic=Plan/)
  await expect(page.getByText('Good evening', { exact: true })).toHaveCount(1)
  await expect(text).toHaveValue('Something else')
  await expect(page.getByRole('link', { name: 'Scheduled messages' })).toHaveCount(0)
  expect((await call(noam, 'get', '/scheduled_messages', {})).scheduled_messages).toEqual([])
  await context.close()
})

test('goes out by itself when its time comes, and leaves the list', async ({ page, browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const noams = await context.newPage()
  await open(noams, '/scheduled')
  await expect(noams.getByText('No scheduled messages')).toBeVisible()
  await open(page, `/channel/${channel}?topic=Soon`)
  await call(noam, 'post', '/scheduled_messages', { type: 'channel', to: String(channel), topic: 'Soon', content: 'On time', scheduled_delivery_timestamp: String(Math.floor(Date.now() / 1000) + 4) })
  const item = noams.locator('main li')
  await expect(item).toContainText('On time')
  await item.getByRole('button', { name: /^Edit/ }).focus()
  await expect(page.getByText('On time', { exact: true })).toBeVisible({ timeout: 20_000 })
  await expect(item).toHaveCount(0)
  await expect(noams.locator('h1').last()).toBeFocused()
  await context.close()
})

test('reminds of a message, with a note', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const page = await context.newPage()
  const sent = await call(ada, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Cups', content: 'Wash the cups' })
  await open(page, `/channel/${channel}?topic=Cups`)
  const message = page.locator(`[data-message="${sent.id as number}"]`)
  const dialog = page.getByRole('dialog')
  await message.hover()
  await message.getByRole('button', { name: 'Message options' }).click()
  await page.getByRole('menuitem', { name: 'Remind me later' }).click()
  await dialog.getByLabel('Note').fill('With soap')
  await checkPage(page)
  await dialog.getByRole('button', { name: 'Remind me' }).click()
  await expect(dialog).toBeHidden()
  await page.getByRole('link', { name: 'Reminders' }).click()
  const item = page.locator('main li')
  await expect(item).toContainText('With soap')
  await expect(item).toContainText('Wash the cups')
  await checkPage(page)
  await item.getByRole('button', { name: /^Delete/ }).click()
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(item).toHaveCount(0)
  await expect(page.locator('h1').last()).toBeFocused()

  // The bot's message has a link to the one it's about.
  await call(noam, 'post', '/reminders', { message_id: String(sent.id), scheduled_delivery_timestamp: String(Math.floor(Date.now() / 1000) + 3), note: 'Now' })
  await expect(item).toContainText('Now')
  await expect(item).toHaveCount(0, { timeout: 20_000 })
  const { messages } = await call(noam, 'get', '/messages', { anchor: 'newest', num_before: '1', num_after: '0', narrow: JSON.stringify([{ operator: 'is', operand: 'dm' }]) }) as unknown as { messages: { sender_id: number; content: string }[] }
  await open(page, `/direct/${messages[0]!.sender_id}`)
  await page.getByRole('link', { name: 'a message' }).click()
  await expect(page).toHaveURL(new RegExp(`/channel/${channel}.*near=${sent.id as number}`))
  await expect(page.getByText('Wash the cups', { exact: true })).toBeVisible()
  await context.close()
})
