// Check message catalogs and literal keys in t(...) calls and route titles.
// Usage: check-locales.mjs [source directory]
import { createHash } from 'node:crypto'
import { existsSync, globSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { basename, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { pluralRule } from '../src/plurals.mjs'

// vue-i18n reads messages with this. One that it refuses would break the whole page.
const { baseCompile } = createRequire(createRequire(import.meta.url).resolve('vue-i18n'))('@intlify/message-compiler')

const [arg, requested, ...reviewed] = process.argv.slice(2)
const report = arg === '--missing' || arg === '--reviewed'
const src = (!report && arg) || fileURLToPath(new URL('../src', import.meta.url))
const read = (file) => JSON.parse(readFileSync(file, 'utf8'))
const placeholders = (text) => (text.match(/\{[^}]*\}/g) ?? []).sort().join(' ')
const sentence = (text) => /[.!?…。！？।][“”’»]*$/u.test(text)

// Words with one agreed translation, wrong words, and the few exceptions. They only
// catch known mistakes. Whether a sentence is right is for people to say.
const rules = read(new URL('translation-rules.json', import.meta.url))
const word = (pattern) => new RegExp(`(?<![\\p{L}\\p{N}])(?:${pattern})(?![\\p{L}\\p{N}])`, 'iu')
const terms = rules.terms.map((term) => ({ ...term, word: word(term.en) }))
const names = rules.names.map((name) => new RegExp(`(?<![A-Za-z_])${name}(?![A-Za-z_])`, 'gu'))
const prose = (text) => text.replace(/\{[^}]*\}/g, '{}').replace(/[\u2066-\u2069]/g, '')
const numbers = (text) => (prose(text).replace(/(?<=\d)[.,\u00a0\u202f](?=\d{3}(?!\d))/g, '').match(/\d+/g) ?? []).sort().join(' ')
const count = (text, mark) => text.split(mark).length - 1
const pairs = [['“', '”'], ['«', '»'], ['「', '」'], ['『', '』']]

/** What is wrong with the words of a translation, if anything. */
function wording(language, key, original, text) {
  const wrong = []
  const [english, own] = [prose(original), prose(text)]
  for (const term of terms) {
    if (term.word.test(english) && term[language] && !term.except?.includes(key) && !new RegExp(term[language], 'iu').test(own)) wrong.push(`doesn’t use the agreed word for “${english.match(term.word)[0]}”`)
  }
  // The names of commands are never translated.
  const words = own.replace(/(?<![A-Za-z_])whisperwell [a-z-]+/g, '')
  for (const [pattern, reason] of Object.entries(rules.never[language] ?? {})) {
    const found = words.match(word(pattern))
    if (found) wrong.push(`has “${found[0]}”, which ${reason}`)
  }
  for (const name of names) for (const found of new Set(english.match(name))) if (!own.includes(found)) wrong.push(`leaves out “${found}”`)
  if (numbers(original) !== numbers(text) && !rules.differentNumbers.includes(key)) wrong.push('has different numbers from English')
  const quotes = rules.quotes[language]
  for (const [open, close] of quotes ? [quotes] : language === 'he' ? [] : pairs) {
    if (count(text, open) !== count(text, close)) wrong.push('has a quotation mark without its partner')
  }
  if (count(text, '"') % 2) wrong.push('has an unmatched straight quote')
  if (language === 'he' && (count(text, '”') % 2 || /[“„]/.test(text))) wrong.push('must quote with ”…”')
  if (count(text, '\u2066') + count(text, '\u2068') !== count(text, '\u2069')) wrong.push('has an isolate that isn’t closed')
  return wrong
}

function frenchSpacing(text) {
  // A URL has its own punctuation.
  const prose = text.replace(/https?:\/\/[^\s«»]*/gu, 'URL')
  return !/(?<!\u202f)[;!?]|(?<!\u00a0)[:»]|«(?!\u00a0)|\s\s[;!?:»]|«\s\s/u.test(prose)
}

const en = read(join(src, 'locales/en.json'))
const folder = join(src, 'locales')
const languages = read(join(folder, 'languages.json'))
const notes = read(join(folder, 'notes.json'))
const problems = []
// Buttons whose name for screen readers says more than the text they show.
const named = new Map()
for (const file of globSync(join(src, '**/*.vue'))) {
  for (const [, name, shown] of readFileSync(file, 'utf8').matchAll(/:aria-label="t\('([^']+)'[^<]*>\s*\{\{ t\('([^']+)'[^}]*\}\}\s*<\//g)) named.set(`${name} ${shown}`, [name, shown])
}
let saveReview
const codes = new Set(languages.map(l => l.code))
if (codes.size !== languages.length || !languages.some(l => l.code === 'en' && l.required)) problems.push('Need unique languages and required English')
for (const file of globSync(join(folder, '*.json'))) {
  const code = basename(file, '.json')
  if (!codes.has(code) && !['languages', 'notes'].includes(code)) problems.push(`Unknown catalog ${code}`)
}
for (const [key, note] of Object.entries(notes)) {
  if (!Object.hasOwn(en, key)) problems.push(`notes.json: "${key}" is not in en.json`)
  if (typeof note !== 'string' || !note.trim()) problems.push(`notes.json: "${key}" needs a note`)
}
for (const [key, text] of Object.entries(en)) {
  if (typeof text !== 'string') continue
  const words = text.toLowerCase().match(/[a-z]+/g) ?? []
  if (words.length <= 2 && words.some(w => rules.ambiguous.includes(w)) && !notes[key]) problems.push(`"${key}" needs a note`)
}

const digest = key => createHash('sha256').update(en[key]).digest('hex').slice(0, 16)
if (report && !codes.has(requested)) throw new Error('Choose a language in languages.json')
for (const { code: language, required, name: own, dir } of languages) {
  if (!/^[a-z]{2}(-[A-Z]{2})?$/.test(language) || typeof own !== 'string' || !own.trim() || !['ltr', 'rtl'].includes(dir) || typeof required !== 'boolean') {
    problems.push(`Invalid language entry: ${language}`)
    continue
  }
  const name = language + '.json'
  const messages = read(join(folder, name))
  const source = join(folder, 'source', name)
  const hashes = existsSync(source) ? read(source) : {}
  const { forms } = pluralRule(language)
  if (arg === '--missing' && language === requested) console.log(`Plural forms: ${forms.join(', ')}`)
  let missing = 0, outdated = 0
  for (const [key, original] of Object.entries(en)) {
    const text = messages[key]
    const fail = (reason) => problems.push(`${name}: "${key}" ${reason}${notes[key] ? ' — ' + notes[key] : ''}`)
    const absent = !Object.hasOwn(messages, key)
    const stale = !required && !absent && typeof original === 'string' && hashes[key] !== digest(key)
    if (stale) outdated++
    if (absent) missing++
    if ((absent || stale) && arg === '--missing' && language === requested) {
      console.log(JSON.stringify({ key, state: absent ? 'missing' : 'outdated', original, text, note: notes[key] }))
    }
    if (absent) {
      if (required) fail('is missing')
      continue
    }
    if (typeof text !== 'string' || !text.trim()) {
      fail('is empty or not text')
      continue
    }
    baseCompile(text, { onError: (error) => fail(`can’t be compiled: ${error.message}`) })
    if (text !== text.trim()) fail('has leading or trailing whitespace')
    if (typeof original !== 'string') continue
    const parts = text.split('|').map(part => part.trim())
    const first = original.split('|')[0].trim()
    if (parts.length !== (original.includes('|') ? forms.length : 1) || parts.some(part => !part)) fail(`has wrong plural forms (expected ${forms.join(', ')})`)
    for (const part of parts) {
      if (placeholders(part) !== placeholders(first)) fail('has different placeholders from English')
      if (language === 'en') continue
      // Thai ends sentences with a space, not with a mark.
      // Greek asks with a semicolon.
      const ending = language === 'el' ? part.replace(/;(?=[»”]*$)/u, '?') : part
      if (language === 'th' ? /[.。]$/u.test(part) : sentence(ending) !== sentence(first)) fail('has different final punctuation from English')
      if (language === 'el' && part.includes('?')) fail('must use ; for questions')
      if (['de', 'fr', 'he'].includes(language) && /["']/.test(part.replaceAll("{'@'}", ''))) fail('has a straight quote or apostrophe')
      if (language === 'fr') {
        if (/[‘`´ʼ]/u.test(part)) fail('must use ’ for apostrophes')
        // A colon that ends a quoted word belongs to it, such as in « role: ».
        if (!frenchSpacing(part.replace(/(?<=«\u00a0[a-z]+):(?=\u00a0»)/gu, ''))) fail('has incorrect French punctuation spacing')
      }
      if (language === 'he' && !/[א-ת]/u.test(part)) fail('has no Hebrew letters')
      wording(language, key, first, part).forEach(fail)
    }
    if (language !== 'en' && text === original && !rules.sharedWords[language]?.includes(text)) fail('is identical to English')
  }
  if (!required) console.log(`${language}: ${missing} missing, ${outdated} outdated`)
  if (arg === '--reviewed' && language === requested) {
    if (required || !reviewed.length) throw new Error('Supply optional language and reviewed keys or --all')
    saveReview = () => {
      for (const key of reviewed[0] === '--all' ? Object.keys(messages) : reviewed) {
        if (!Object.hasOwn(messages, key)) throw new Error(`No translation for ${key}`)
        hashes[key] = digest(key)
      }
      mkdirSync(join(folder, 'source'), { recursive: true })
      writeFileSync(source, JSON.stringify(hashes, Object.keys(messages).sort(), 2) + '\n')
    }
  }
  // People who control Whisperwell by voice say the words that they see.
  for (const [name, shown] of named.values()) {
    if (typeof messages[name] !== 'string' || typeof messages[shown] !== 'string') continue
    const words = messages[shown].toLowerCase().replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    if (!new RegExp(`(?<![\\p{L}\\p{N}])${words}(?![\\p{L}\\p{N}])`, 'u').test(messages[name].toLowerCase())) problems.push(`${language}.json: "${name}" must contain “${messages[shown]}”, the text that people see on the button`)
  }
  // The same English says the same everywhere, unless the rules list it.
  const same = new Map()
  for (const [key, original] of Object.entries(en)) {
    if (language === 'en' || typeof messages[key] !== 'string' || rules.differentWords[original]?.includes(language)) continue
    const first = same.get(original)
    if (!first) same.set(original, key)
    else if (messages[first] !== messages[key]) problems.push(`${name}: "${key}" differs from "${first}", which is the same in English`)
  }
  for (const key of Object.keys(messages)) if (!Object.hasOwn(en, key)) problems.push(`${name}: "${key}" is not in en.json`)
}

const areas = new Set(Object.keys(en).filter((key) => key.includes('.')).map((key) => key.split('.')[0]))
for (const file of globSync(join(src, '**/*.{ts,vue}'))) {
  if (file.endsWith('.test.ts') || file.endsWith('schema.d.ts')) continue
  const code = readFileSync(file, 'utf8')
  for (const [, key] of code.matchAll(/(?:\bt\(\s*|\bmeta: \{ title: )['"`]([^'"`]+)['"`]/g)) {
    if (!Object.hasOwn(en, key)) problems.push(`${file}: "${key}" is not in en.json`)
  }
  // Keys that the code chooses first, such as problem.value = 'error.text'.
  for (const [, key] of code.matchAll(/'([a-z][A-Za-z]*(?:\.[A-Za-z][\w-]*)+)'/g)) {
    if (areas.has(key.split('.')[0]) && !Object.hasOwn(en, key)) problems.push(`${file}: '${key}' looks like a message but is not in en.json`)
  }
}

if (problems.length > 0) {
  console.error(problems.join('\n'))
  process.exit(1)
}
saveReview?.()
console.log(`${languages.length} languages checked against ${Object.keys(en).length} messages.`)
