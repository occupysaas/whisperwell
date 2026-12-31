// Takes the pictures of the README, from a server that `whisperwell demo` has filled:
//   node scripts/screenshots.mjs http://127.0.0.1:8080 ada@example.com PASSWORD ../docs/screenshots
import { chromium } from '@playwright/test'

const [site, email, password, folder] = process.argv.slice(2)
const browser = await chromium.launch()
const ada = await browser.newContext({ baseURL: site, deviceScaleFactor: 2 })
await ada.request.post('/whisperwell/1/session', { data: { email, password } })
const { streams } = await (await ada.request.get('/json/streams')).json()
const channels = Object.fromEntries(streams.map((c) => [c.name, c.stream_id]))

async function shoot(name, path, { theme = 'light', width = 1280, height = 800, ready } = {}) {
  const page = await ada.newPage()
  await page.setViewportSize({ width, height })
  await page.addInitScript((t) => {
    localStorage.setItem('whisperwell.locale', 'en')
    localStorage.setItem('whisperwell.theme', t)
  }, theme)
  await page.goto(path)
  await page.getByText(ready).first().waitFor()
  await page.evaluate(() => document.fonts.ready)
  await page.screenshot({ path: `${folder}/${name}.png`, animations: 'disabled' })
  await page.close()
}
// The inbox first, as opening a conversation marks it as read.
await shoot('inbox', '/', { ready: 'Friday lunch' })
await shoot('dark', `/channel/${channels.engineering}`, { theme: 'dark', ready: 'All checks pass' })
await shoot('conversation', `/channel/${channels.design}?topic=New+onboarding`, { height: 880, ready: 'check the wording' })
await shoot('phone', `/channel/${channels.design}?topic=New+onboarding`, { width: 390, height: 780, ready: 'check the wording' })
await shoot('search', '/search?q=import', { ready: 'Nobody noticed the link' })
await shoot('settings', '/administration/messages', { ready: 'How long people can edit them' })
await browser.close()
