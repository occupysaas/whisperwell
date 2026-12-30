import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { licenseTexts } from '../licenses.ts'

function module(license, files) {
  const folder = join(mkdtempSync(join(tmpdir(), 'whisperwell-')), 'node_modules/@s/x')
  mkdirSync(folder, { recursive: true })
  writeFileSync(join(folder, 'package.json'), JSON.stringify({ name: '@s/x', version: '1.2.3', license }))
  for (const [name, text] of Object.entries(files)) writeFileSync(join(folder, name), text)
  return join(folder, 'dist/index.js')
}

test('licence texts of packages, helpers, Tailwind and the font', () => {
  const text = licenseTexts([module('MIT', { LICENSE: 'the terms', NOTICE: 'the notice' }), '\0vite/preload-helper.js', '/app/src/main.ts'])
  for (const part of ['@s/x 1.2.3', 'the terms', 'the notice', 'vite ', 'tailwindcss ', 'SIL OPEN FONT LICENSE']) assert.ok(text.includes(part), part)
  assert.ok(!text.includes('Bundled dependencies'))
})
test('a missing licence text fails', () => {
  assert.throws(() => licenseTexts([module('MIT', { NOTICE: 'only a notice' })]), /no licence text/)
})
test('a licence that is not accepted fails', () => {
  assert.throws(() => licenseTexts([module('GPL-3.0-only', { LICENSE: 'x' })]), /licence review/)
})
test('an unknown helper fails', () => {
  assert.throws(() => licenseTexts(['\0other/helper.js']), /Don't know/)
})
