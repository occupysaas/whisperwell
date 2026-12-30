import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import type { Plugin } from 'vite'

const root = import.meta.dirname
const accepted: string[] = JSON.parse(readFileSync(join(root, 'scripts/accepted-licenses.json'), 'utf8'))

// Build tools add small helpers of their own to the bundle, under made-up names.
const helpers = [
  ['\0rolldown/', 'rolldown'],
  ['\0vite/', 'vite'],
  ['\0plugin-vue:', '@vitejs/plugin-vue'],
] as const

/** The folder of the npm package that a bundled module comes from, if any. */
function packageOf(id: string): string | undefined {
  const inPackage = /^\0?(.*\/node_modules\/(?:@[^/]+\/)?[^/]+)\//.exec(id.replaceAll('\\', '/'))?.[1]
  if (inPackage) return inPackage
  if (!id.startsWith('\0')) return undefined
  const helper = helpers.find(([prefix]) => id.startsWith(prefix))
  if (!helper) throw new Error(`Don't know which package's licence covers ${JSON.stringify(id)}. Add it to web/licenses.ts.`)
  return join(root, 'node_modules', helper[1])
}

function licenseOf(folder: string): { name: string; text: string } {
  const { name, version, license } = JSON.parse(readFileSync(join(folder, 'package.json'), 'utf8'))
  if (!accepted.includes(license)) throw new Error(`${name} needs a licence review (see PORTING.md, "Dependencies"): ${license ?? 'no licence'}`)
  const files = readdirSync(folder).filter((f) => /^(licen[cs]e|notice|copying)(\.(md|txt))?$/i.test(f)).sort()
  if (!files.some((f) => !/^notice/i.test(f))) throw new Error(`${name} is in the web app but has no licence text`)
  // Vite's file goes on with the packages inside Vite itself, which we don't ship.
  const text = files.map((f) => readFileSync(join(folder, f), 'utf8').split('\n# Licenses of bundled dependencies')[0]!.trim()).join('\n\n')
  return { name: `${name} ${version}`, text }
}

/** The licence texts for everything in the web app that others made. */
export function licenseTexts(ids: Iterable<string>): string {
  // Tailwind's styles are in the CSS, which doesn't say where it came from.
  const folders = new Set([join(root, 'node_modules/tailwindcss').replaceAll('\\', '/')])
  for (const id of ids) {
    const folder = packageOf(id)
    if (folder) folders.add(folder.replaceAll('\\', '/'))
  }
  const parts = [...folders].map(licenseOf).sort((a, b) => (a.name < b.name ? -1 : 1))
  parts.push({ name: 'The font Glacial Indifference', text: readFileSync(join(root, 'src/assets/fonts/OFL.txt'), 'utf8').trim() })
  const line = '='.repeat(80)
  return parts.map(({ name, text }) => `${line}\n${name}\n${line}\n\n${text}\n`).join('\n')
}

/** Puts licenses.txt in the build, so that it travels with every copy. */
export const licenses: Plugin = {
  name: 'licenses',
  generateBundle(_, bundle) {
    const ids = Object.values(bundle).flatMap((file) => (file.type === 'chunk' ? Object.keys(file.modules) : []))
    this.emitFile({ type: 'asset', fileName: 'licenses.txt', source: licenseTexts(ids) })
  },
}
