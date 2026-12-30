import AxeBuilder from '@axe-core/playwright'
import { expect, type Page } from '@playwright/test'
import { misaligned } from './alignment'

/** Opens a page with a language and theme already chosen. */
export async function open(page: Page, path: string, locale = 'en', theme = 'light') {
  await page.addInitScript(([l, t]) => {
    localStorage.setItem('whisperwell.locale', l!)
    localStorage.setItem('whisperwell.theme', t!)
  }, [locale, theme])
  await page.goto(path)
  await page.locator('h1').first().waitFor({ state: 'attached' })
  await page.evaluate(() => document.fonts.ready)
}

/** Checks the page or open dialog after its contents have loaded. */
export async function checkPage(page: Page) {
  await expect(page.locator('.animate-spin:visible')).toHaveCount(0)
  expect(await misaligned(page)).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}
