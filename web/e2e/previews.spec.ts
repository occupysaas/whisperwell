import { createServer } from 'node:http'
import { deflateSync } from 'node:zlib'
import { expect, request, test, type APIRequestContext } from '@playwright/test'
import { call, checkPage, open, unique } from './helpers'

/** A red PNG of 8 × 8. */
function red() {
  const crc = (data: Buffer) => {
    let c = ~0
    for (const byte of data) for (let i = 0, x = (c ^ byte) & 255; i < 9; i++) c = i < 8 ? (x = x & 1 ? (x >>> 1) ^ 0xEDB88320 : x >>> 1, c) : (c >>> 8) ^ x
    return ~c >>> 0
  }
  const part = (kind: string, data: Buffer) => {
    const body = Buffer.concat([Buffer.from(kind), data])
    const size = Buffer.alloc(4)
    const sum = Buffer.alloc(4)
    size.writeUInt32BE(data.length)
    sum.writeUInt32BE(crc(body))
    return Buffer.concat([size, body, sum])
  }
  const rows = Buffer.concat(Array.from({ length: 8 }, () => Buffer.concat([Buffer.from([0]), Buffer.alloc(24, Buffer.from([255, 0, 0]))])))
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), part('IHDR', Buffer.from('00000008000000080802000000', 'hex')), part('IDAT', deflateSync(rows)), part('IEND', Buffer.alloc(0))])
}

const site = process.env.LINKED_SITE!
const other = createServer((asked, answer) => {
  if (asked.url === '/pot.png') return answer.setHeader('Content-Type', 'image/png').end(red())
  const picture = asked.url === '/pot' ? '<meta property="og:image" content="/pot.png">' : ''
  return answer.setHeader('Content-Type', 'text/html').end(`<title>Page ${asked.url}</title><meta name="description" content="A warm &lt;b&gt;drink&lt;/b&gt;">${picture}`)
})
let ada: APIRequestContext
test.beforeAll(async ({ baseURL }) => {
  await new Promise<void>((ready) => other.listen(Number(new URL(site).port), '127.0.0.1', ready))
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
})
test.afterAll(async () => {
  await call(ada, 'patch', '/realm', { inline_url_embed_preview: 'false' })
  await ada.dispose()
  await new Promise((closed) => other.close(closed))
})

test('shows what linked pages are about, once an administrator wants it', async ({ page }) => {
  const problems: string[] = []
  page.on('console', (m) => m.type() === 'error' && problems.push(m.text()))
  const name = `Links ${unique()}`
  await call(ada, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const { stream_id: to } = await call(ada, 'get', '/get_stream_id', { stream: name })

  await open(page, '/administration/messages')
  const wanted = page.getByRole('checkbox', { name: 'Show previews of linked pages' })
  await expect(wanted).not.toBeChecked()
  const saved = page.waitForResponse((r) => r.url().endsWith('/json/realm') && r.request().method() === 'PATCH')
  await wanted.check()
  expect((await saved).status()).toBe(200)
  await expect(wanted).toBeChecked()
  await checkPage(page)

  // The message is there at once, and its preview comes by itself.
  await open(page, `/channel/${String(to)}?topic=Tea`)
  const field = page.getByRole('textbox', { name: 'Message' })
  await field.fill(`Look: ${site}/pot and ${site}/cup`)
  await field.press('Enter')
  const previews = page.locator('.message_embed')
  await expect(previews).toHaveCount(2)
  await expect(previews.first()).toContainText('A warm <b>drink</b>')
  await expect(previews.first().getByRole('link', { name: 'Page /pot' })).toHaveAttribute('href', `${site}/pot`)
  const picture = previews.first().locator('img')
  await expect.poll(() => picture.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(8)
  expect(new URL((await picture.evaluate((i: HTMLImageElement) => i.src))).origin).toBe(new URL(page.url()).origin)
  await expect(previews.nth(1).locator('img')).toHaveCount(0)
  await expect(page.locator('[data-message]').last()).not.toContainText('Edited')
  await expect(previews.nth(1)).toBeInViewport({ ratio: 1 })
  await checkPage(page)
  await page.screenshot({ path: 'test-results/link-previews.png' })
  expect(problems).toEqual([])

  // On a phone, and in the dark.
  await page.setViewportSize({ width: 360, height: 740 })
  await open(page, `/channel/${String(to)}?topic=Tea`, 'en', 'dark')
  await expect(previews).toHaveCount(2)
  await checkPage(page)
  await page.screenshot({ path: 'test-results/link-previews-phone.png' })
})
