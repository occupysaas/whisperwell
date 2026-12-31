import { expect, request, test, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

/** A PNG that the page draws: red on the left and blue on the right. */
const draw = async (page: Page, width: number, height: number) => Buffer.from(await page.evaluate(([w, h]) => {
  const canvas = Object.assign(document.createElement('canvas'), { width: w, height: h })
  const pen = canvas.getContext('2d')!
  pen.fillStyle = 'red'
  pen.fillRect(0, 0, w! / 2, h!)
  pen.fillStyle = 'blue'
  pen.fillRect(w! / 2, 0, w! / 2, h!)
  return canvas.toDataURL().split(',')[1]!
}, [width, height]), 'base64')

test('shows pictures in messages, and one large', async ({ page, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  const name = `Photos ${unique()}`
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const { stream_id: to } = await call(ada, 'get', '/get_stream_id', { stream: name })
  await open(page, `/channel/${String(to)}?topic=Trip`)

  // Uploaded and sent like any file.
  await page.locator('input[type=file]').setInputFiles({ name: 'the lake.png', mimeType: 'image/png', buffer: await draw(page, 1600, 800) })
  const field = page.getByRole('textbox', { name: 'Message' })
  await expect(field).toHaveValue(/\[the lake\.png\]\(\/user_uploads\//)
  await field.press('Enter')
  const link = page.getByRole('link', { name: 'the lake.png' }).filter({ has: page.locator('img') })
  const small = link.locator('img')
  await expect(small).toBeVisible()
  await expect.poll(() => small.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(840)
  const box = (await small.boundingBox())!
  expect(Math.round(box.width / box.height)).toBe(2)
  expect(box.width).toBeLessThanOrEqual(354)
  await checkPage(page)

  // With the keyboard, and the focus comes back.
  await link.focus()
  await page.keyboard.press('Enter')
  const dialog = page.getByRole('dialog', { name: 'the lake.png' })
  const large = dialog.getByRole('img', { name: 'the lake.png' })
  await expect.poll(() => large.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(1600)
  await checkPage(page)
  await page.screenshot({ path: 'test-results/picture-large.png' })
  const started = page.waitForEvent('download')
  await dialog.getByRole('link', { name: 'Download' }).click()
  expect((await started).suggestedFilename()).toBe('the lake.png')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(link).toBeFocused()
  await page.screenshot({ path: 'test-results/picture-message.png' })

  // On a phone, both fit.
  await page.setViewportSize({ width: 360, height: 700 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  await link.click()
  await expect(large).toBeVisible()
  const wide = (await large.boundingBox())!
  expect(wide.x).toBeGreaterThanOrEqual(0)
  expect(wide.x + wide.width).toBeLessThanOrEqual(360)
  expect(Math.round(wide.width / wide.height)).toBe(2)
  await page.screenshot({ path: 'test-results/picture-phone.png' })
  await page.goBack()
  await expect(dialog).toBeHidden()
})

test('leaves the link when a picture was deleted', async ({ page, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  await open(page, '/')
  const sent = await ada.post('/json/user_uploads', { multipart: { file: { name: 'gone.png', mimeType: 'image/png', buffer: await draw(page, 40, 40) } } })
  const { url } = await sent.json() as { url: string }
  const name = `Photos ${unique()}`
  await call(ada, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const { stream_id: to } = await call(ada, 'get', '/get_stream_id', { stream: name })
  await call(ada, 'post', '/messages', { type: 'channel', to: String(to), topic: 'Trip', content: `[gone](${url})\n\nIn a line: ![this one](${url})` })
  await open(page, `/channel/${String(to)}?topic=Trip`)
  await expect(page.locator('.picture img')).toHaveCount(2)
  await expect(page.locator('.picture img').first()).toBeVisible()
  await page.getByRole('link', { name: 'this one' }).click()
  await expect(page.getByRole('dialog', { name: 'this one' }).getByRole('img', { name: 'this one' })).toBeVisible()
  await page.keyboard.press('Escape')
  const { attachments } = await call(ada, 'get', '/attachments', {}) as { attachments: { id: number; name: string }[] }
  await call(ada, 'delete', `/attachments/${String(attachments.find((a) => a.name === 'gone.png')!.id)}`, {})
  await page.reload()
  await expect(page.getByText('In a line:')).toBeVisible()
  await expect(page.locator('.picture img:visible')).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'gone', exact: true })).toHaveCount(1)
  await expect(page.getByRole('link', { name: 'this one' })).toBeVisible()
})

test('shows the picture that someone chose beside their messages', async ({ page, browser, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  const name = `Faces ${unique()}`
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const { stream_id: to } = await call(ada, 'get', '/get_stream_id', { stream: name })
  await call(noam, 'post', '/messages', { type: 'channel', to: String(to), topic: 'Hello', content: 'It is me' })
  await open(page, `/channel/${String(to)}?topic=Hello`)
  const message = page.getByRole('article').filter({ hasText: 'It is me' })
  await expect(message.getByText('N', { exact: true })).toBeVisible()

  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const own = await context.newPage()
  await open(own, '/')
  await own.getByRole('button', { name: 'Your account' }).click()
  await own.getByRole('menuitem', { name: 'Your account' }).click()
  const dialog = own.getByRole('dialog', { name: 'Your account' })
  const file = dialog.locator('input[type=file]')
  await file.setInputFiles({ name: 'me.png', mimeType: 'image/png', buffer: Buffer.from('not a picture') })
  await expect(dialog.getByRole('alert').filter({ hasText: 'can’t be used' })).toBeVisible()
  await file.setInputFiles({ name: 'me.png', mimeType: 'image/png', buffer: await draw(own, 400, 200) })
  await expect(dialog.getByText('Picture saved.')).toBeVisible()
  await expect(dialog.getByText('can’t be used')).toBeHidden()
  await expect.poll(() => dialog.locator('img').evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(100)
  await checkPage(own)
  await own.screenshot({ path: test.info().outputPath('account.png') })

  // Others see it at once.
  await expect(message.locator('img')).toBeVisible()
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('message.png') })
  await dialog.getByRole('button', { name: 'Remove picture' }).click()
  await expect(dialog.getByText('Picture removed.')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Choose a picture' })).toBeFocused()
  await expect(message.locator('img')).toHaveCount(0)
  await context.close()
})
