// Checks that the type checker still finds errors in .vue files. The package
// that teaches TypeScript to read them is an alpha: a version that silently
// skipped a file would otherwise look like a clean pass.
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
const run = spawnSync(
  process.execPath,
  ['node_modules/typescript/bin/tsc', '--runExternalCode', '--noEmit', '--pretty', 'false', '-p', 'types-canary'],
  { cwd: root, encoding: 'utf8' },
)
const output = run.stdout + run.stderr
const missing = ['TS2322', 'missingInTemplate'].filter((sign) => !output.includes(sign))
if (run.status === 0 || missing.length > 0) {
  console.error(`Type checking no longer finds errors in .vue files. Not reported: ${missing.join(', ')}\n${output}`)
  process.exit(1)
}
console.log('Type checking finds errors in both the script and the template of a .vue file.')
