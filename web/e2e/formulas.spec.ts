import { expect, request, test } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

test('shows formulas, and only the source of those that can’t be read', async ({ page, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  const name = `Maths ${unique()}`
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const { stream_id: to } = await call(ada, 'get', '/get_stream_id', { stream: name })
  const long = Array.from({ length: 60 }, (_, i) => `x_{${i}}`).join('+')
  const { id } = await call(noam, 'post', '/messages', { type: 'channel', to: String(to), topic: 'Roots', content: `So $$x = \\frac{-b \\pm \\sqrt{b^2-4ac}}{2a}$$, not $$\\oops{**a**}$$ or $$\\href{https://example.com}{x}$$.\n\`\`\`math\n\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix} \\cdot \\boxed{\\sum_{i=0}^{n} \\hat{x}_i} \\cancel{yz} \\bcancel{ab} \\sout{cd} \\xcancel{ef}\n\`\`\`\n\`\`\`math\n${long}\n\`\`\`\nAnd $$${long}$$ too.\n\`\`\`math\n\\begin{align} x &= 1 \\\\ y &= 2 \\end{align}\n\`\`\`` })
  await open(page, `/channel/${String(to)}?topic=Roots`)
  const message = page.locator(`[data-message="${String(id)}"]`)
  const formulas = message.locator('math')
  await expect(formulas).toHaveCount(6)
  await expect(message.locator('.tex-error')).toHaveText('$$\\oops{**a**}$$')
  await expect(message.locator('math a')).toHaveCount(0)
  // The browser lays it out: a fraction is higher than a line, and its source isn't seen.
  const box = (await formulas.first().locator('mfrac').boundingBox())!
  expect(box.height).toBeGreaterThan(24)
  await expect(formulas.first().locator('annotation')).toBeHidden()
  // A long one scrolls by itself.
  await page.setViewportSize({ width: 390, height: 800 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await expect(message.locator('.katex-display[tabindex]')).toHaveCount(1)
  await expect(message.locator('.katex.wide[tabindex]')).toHaveCount(1)
  await checkPage(page)
  await message.screenshot({ path: 'test-results/formulas-phone.png' })
  await page.setViewportSize({ width: 1100, height: 800 })
  await message.screenshot({ path: 'test-results/formulas.png' })
  // Found by what was typed.
  await open(page, `/search?q=frac`)
  await expect(page.locator('math').first()).toBeVisible()
})
