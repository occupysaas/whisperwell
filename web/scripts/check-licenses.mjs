// Checks every npm package in the lockfile against the dependency rules in
// PORTING.md. A licence that isn't listed fails, so a new one always gets
// looked at by a person.
// Usage: check-licenses.mjs [lockfile]
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const anywhere = new Set(JSON.parse(readFileSync(new URL('accepted-licenses.json', import.meta.url), 'utf8')))
// Build and test tools only. These never become part of what Whisperwell ships.
const toolsOnly = new Set(['BlueOak-1.0.0', 'MPL-2.0', 'PSF-2.0', 'Python-2.0'])

// "(MIT OR CC0-1.0)" lets us pick, so one accepted choice is enough. Anything
// more involved, such as AND, is left for a person.
const choices = (license = '') => license.replace(/^\((.*)\)$/, '$1').split(' OR ')

const lockfile = process.argv[2] ?? fileURLToPath(new URL('../package-lock.json', import.meta.url))
const { packages } = JSON.parse(readFileSync(lockfile, 'utf8'))
const problems = []
let count = 0

// What we ship: our dependencies and theirs. npm's own dev flags don't answer
// this, because a package that can optionally work with a build tool makes npm
// count the tool too.
const shipped = new Set()
function ship(from) {
  const { dependencies, optionalDependencies, peerDependencies, peerDependenciesMeta } = packages[from]
  const peers = Object.keys(peerDependencies ?? {}).filter((n) => !peerDependenciesMeta?.[n]?.optional)
  for (const name of [...Object.keys({ ...dependencies, ...optionalDependencies }), ...peers]) {
    // Node looks in the package's own node_modules first, then further up.
    let base = from
    while (base && !packages[`${base}/node_modules/${name}`]) base = base.replace(/\/?node_modules\/(?:@[^/]+\/)?[^/]+$/, '')
    const path = `${base && `${base}/`}node_modules/${name}`
    if (!packages[path] || shipped.has(path)) continue
    shipped.add(path)
    ship(path)
  }
}
ship('')

for (const [path, { license }] of Object.entries(packages)) {
  if (path === '') continue
  count++
  if (choices(license).some((l) => anywhere.has(l))) continue
  if (!shipped.has(path) && choices(license).some((l) => toolsOnly.has(l))) continue
  problems.push(`${path}: ${license ?? 'no licence'}`)
}

if (problems.length > 0) {
  console.error(`These packages need a licence review (see PORTING.md, "Dependencies"):\n${problems.join('\n')}`)
  process.exit(1)
}
console.log(`${count} npm packages have an accepted licence. ${shipped.size} of them ship with Whisperwell.`)
