import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

const run = (script, arg) =>
  spawnSync(process.execPath, [fileURLToPath(new URL(script, import.meta.url)), arg], { encoding: 'utf8' })

function locales(files) {
  const dir = mkdtempSync(join(tmpdir(), 'whisperwell-'))
  mkdirSync(join(dir, 'locales'))
  mkdirSync(join(dir, 'locales/source'))
  const codes = Object.keys(files).filter((name) => /^locales\/[a-z]{2}(-[A-Z]{2})?\.json$/.test(name)).map((name) => name.slice(8, -5))
  writeFileSync(join(dir, 'locales/languages.json'), JSON.stringify(codes.map((code) => ({ code, name: code, dir: 'ltr', required: true }))))
  writeFileSync(join(dir, 'locales/notes.json'), '{}')
  for (const [name, content] of Object.entries(files)) writeFileSync(join(dir, name), content)
  return run('check-locales.mjs', dir)
}

const en = '{"a": "Hi {name}"}'
test('complete languages pass', () => {
  const r = locales({ 'locales/en.json': en, 'locales/de.json': '{"a": "Hallo {name}"}', 'x.ts': "t('a')" })
  assert.equal(r.status, 0, r.stderr)
})
for (const [name, de, code, message] of [
  ['a missing message', '{}', '', /"a" is missing/],
  ['an empty message', '{"a": " "}', '', /empty/],
  ['a lost placeholder', '{"a": "Hallo"}', '', /placeholders/],
  ['an unknown message', '{"a": "{name}", "b": "x"}', '', /"b" is not in en/],
  ['an unknown key in code', '{"a": "{name}"}', "t('gone')", /"gone" is not in en/],
]) {
  test(`${name} fails`, () => {
    const r = locales({ 'locales/en.json': en, 'locales/de.json': de, 'x.ts': code })
    assert.equal(r.status, 1)
    assert.match(r.stderr, message)
  })
}

test('localized punctuation, reordered placeholders and shared terms pass', () => {
  const r = locales({
    'locales/en.json': JSON.stringify({ a: 'Use {first} and {second}?', b: 'Administration' }),
    'locales/de.json': JSON.stringify({ a: '„{second}“ und „{first}“ verwenden?', b: 'Verwaltung' }),
    'locales/fr.json': JSON.stringify({ a: 'C’est ici\u00a0: «\u00a0{first}\u00a0»\u202f; voir https://example.com\u202f! Et {second}\u202f?', b: 'Administration' }),
    'locales/he.json': JSON.stringify({ a: 'להשתמש ב־{first} וב־{second}?', b: 'ניהול' }),
    'locales/pt-BR.json': JSON.stringify({ a: 'Use {first} e {second}.', b: 'Administração' }),
  })
  assert.equal(r.status, 0, r.stderr)
})

for (const [language, original, translation, message] of [
  ['de', 'Hi {name}', 'Hallo {user}', /placeholders/],
  ['fr', 'Hi {name}', 'Bonjour {name} {name}', /placeholders/],
  ['he', 'Hello', 'שלום {name}', /placeholders/],
  ['pt-BR', 'Hello', '', /empty/],
  ['de', 'Hello', ' Hallo', /whitespace/],
  ['he', 'Hello', 'שלום\u00a0', /whitespace/],
  ['fr', 'Hello!', 'Bonjour !', /spacing/],
  ['fr', 'Hello?', 'Bonjour\u00a0?', /spacing/],
  ['fr', 'Hello; bye', 'Bonjour; au revoir', /spacing/],
  ['fr', 'Edit: name', 'Modifier\u202f: nom', /spacing/],
  ['fr', '“Name”', '« Nom\u00a0»', /spacing/],
  ['fr', '“Name”', '«\u00a0Nom »', /spacing/],
  ['fr', 'The team', 'L‘équipe', /apostrophe/],
  ['fr', 'The team', "L'équipe", /apostrophe/],
  ['fr', '“Name”', '"Nom"', /quote/],
  ['de', '“Name”', '"Name"', /quote/],
  ['he', '“Name”', '"שם"', /quote/],
  ['he', 'Token', 'API', /Hebrew letters/],
  ['de', 'Hello.', 'Hallo', /punctuation/],
  ['pt-BR', 'Hello', 'Olá!', /punctuation/],
  ['fr', 'Loading…', 'Chargement', /punctuation/],
  ['fr', 'Name', 'Name', /identical/],
  ['pt-BR', 'Save', 'Save', /identical/],
  ['he', 'Save', 'Save', /identical/],
  ['de', 'Save', 'Save', /identical/],
]) {
  test(`${language} rejects ${JSON.stringify(translation)} for ${original}`, () => {
    const r = locales({
      'locales/en.json': JSON.stringify({ a: original }),
      [`locales/${language}.json`]: JSON.stringify({ a: translation }),
    })
    assert.equal(r.status, 1)
    assert.match(r.stderr, message)
  })
}

for (const [language, original, translation, message] of [
  ['de', 'Rename group', 'Team umbenennen', /agreed word for “group”/],
  ['pt-BR', 'Two groups', 'Dois agrupados', /agreed word for “groups”/],
  ['fr', 'Channels', 'Chaînes', /agreed word for “Channels”/],
  ['he', 'API tokens', 'אסימונים', /agreed word for “API tokens”/],
  ['de', 'Try again.', 'Versuch es mit deinem Namen.', /“deinem”, which is informal/],
  ['fr', 'Your name', 'Ton nom', /“Ton”, which is informal/],
  ['pt-BR', 'Save', 'Guardar', /European Portuguese/],
  ['de', 'Ask Whisperwell', 'Hier fragen', /leaves out “Whisperwell”/],
  ['fr', 'At most 1,000', 'Au plus 1 000', /different numbers/],
  ['pt-BR', 'After 12 hours', 'Depois de 21 horas', /different numbers/],
  ['de', 'At most 10,000', 'Höchstens 1\u00a0000', /different numbers/],
  ['de', 'Run whisperwell allow-passwords', 'Führen Sie whisperwell erlauben aus', /leaves out “whisperwell allow-passwords”/],
  ['de', 'Say “yes”', '„Ja sagen', /partner/],
  ['he', 'Say “yes”', 'אמרו “כן”', /must quote/],
  ['he', 'Use HTTPS', 'השתמשו ב־\u2066HTTPS', /isolate/],
]) {
  test(`${language} wording rejects ${JSON.stringify(translation)} for ${original}`, () => {
    const r = locales({ 'locales/en.json': JSON.stringify({ a: original }), [`locales/${language}.json`]: JSON.stringify({ a: translation }) })
    assert.equal(r.status, 1)
    assert.match(r.stderr, message)
  })
}

for (const [language, original, translation] of [
  ['de', 'Two groups and {status} at 1,000', 'Zwei Gruppen und {status} bei 1.000'],
  ['fr', 'At most 1,000', 'Au plus 1\u202f000'],
  ['de', 'At most 10,000', 'Höchstens 10\u00a0000'],
  ['pt-BR', 'Run whisperwell guardar', 'Execute whisperwell guardar'],
  ['he', 'This API token', 'אסימון ה־\u2066API\u2069 הזה'],
  ['fr', 'By email', 'Par e-mail'],
]) {
  test(`${language} wording accepts ${JSON.stringify(translation)}`, () => {
    const r = locales({ 'locales/en.json': JSON.stringify({ a: original }), [`locales/${language}.json`]: JSON.stringify({ a: translation }) })
    assert.equal(r.status, 0, r.stderr)
  })
}

test('the same English must be translated the same way', () => {
  const en = JSON.stringify({ a: 'Delete', b: 'Delete' })
  const r = locales({ 'locales/en.json': en, 'locales/de.json': JSON.stringify({ a: 'Löschen', b: 'Entfernen' }) })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /"b" differs from "a"/)
})

test('a hidden name must have the words that the button shows', () => {
  const page = `<AppButton :aria-label="t('a.sendNamed', { name })" @click="send">{{ t('a.send') }}</AppButton>`
  const check = (named) => locales({ 'x.vue': page,
    'locales/en.json': '{"a.send": "Send", "a.sendNamed": "Send {name}"}', 'locales/hu.json': JSON.stringify({ 'a.send': 'Küldés', 'a.sendNamed': named }) })
  assert.equal(check('Küldés: {name}').status, 0)
  assert.match(check('{name} küldése').stderr, /hu\.json: "a\.sendNamed" .*“Küldés”/)
})

test('a message that the code chooses first must exist', () => {
  const r = locales({ 'locales/en.json': '{"error.text": "Hi"}', 'x.ts': "problem.value = 'error.gone'; path = 'other.gone'" })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /'error.gone' looks like a message/)
  assert.doesNotMatch(r.stderr, /other/)
})

for (const [name, entry, status] of [
  ['MIT', { license: 'MIT' }, 0],
  ['a choice that includes MIT', { license: '(MIT OR GPL-3.0-only)' }, 0],
  ['MIT together with GPL', { license: '(MIT AND GPL-3.0-only)' }, 1],
  ['MPL in a tool', { license: 'MPL-2.0', dev: true }, 0],
  ['MPL in what we ship', { license: 'MPL-2.0' }, 1],
  ['AGPL in a tool', { license: 'AGPL-3.0-only', dev: true }, 1],
  ['a commercial licence', { license: 'SEE LICENSE IN LICENSE.md' }, 1],
  ['no licence', {}, 1],
]) {
  test(`licence check: ${name} ${status ? 'fails' : 'passes'}`, () => {
    const file = join(mkdtempSync(join(tmpdir(), 'whisperwell-')), 'package-lock.json')
    writeFileSync(file, JSON.stringify({ packages: { '': { [entry.dev ? 'devDependencies' : 'dependencies']: { x: '1' } }, 'node_modules/x': entry } }))
    assert.equal(run('check-licenses.mjs', file).status, status)
  })
}

for (const [name, file, line, status] of [
  ['a field beside a button fails', 'pages/A.vue', '<template><div class="flex gap-2"><FormField />\n<AppButton /></div></template>', 1],
  ['fields in a responsive grid fail', 'pages/A.vue', '<template><div class="grid sm:grid-cols-2"><FormField /><FormField /></div></template>', 1],
  ['a vertical stack passes', 'pages/A.vue', '<template><div class="flex flex-col"><FormField /><AppButton /></div></template>', 0],
  ['a form row passes', 'pages/A.vue', '<template><FormRow><FormField /><FormActions><AppButton /></FormActions></FormRow></template>', 0],
  ['a hand-aligned row fails', 'pages/A.vue', '<div class="flex items-end gap-2">', 1],
  ['hand-aligned CSS fails', 'pages/A.vue', '.row { align-items: flex-end; }', 1],
  ['a raw input fails', 'pages/A.vue', '<input v-model="x" />', 1],
  ['a raw button fails', 'pages/A.vue', '<button', 1],
  ['a browser dialog fails', 'pages/A.vue', "if (confirm('Sure?')) go()", 1],
  ['a left margin fails, also in src/ui', 'ui/A.vue', '<p class="ml-2">', 1],
  ['a form in a page fails', 'pages/A.vue', '<template><form /></template>', 1],
  ['a save button in a page fails', 'pages/A.vue', `<template><AppButton>{{ t('action.save') }}</AppButton></template>`, 1],
  ['a form in a dialog passes', 'pages/A.vue', `<template><AppDialog><form /><template #footer><AppButton>{{ t('action.save') }}</AppButton></template></AppDialog></template>`, 0],
  ['editing in place fails', 'pages/A.vue', '<template><InlineEdit /></template>', 1],
  ['shared components may hold raw controls', 'ui/A.vue', '<input class="items-end" />', 0],
  ['shared components pass in pages', 'pages/A.vue', '<FormRow><AppButton class="ms-2 justify-end" /></FormRow>', 0],
]) {
  test(`interface check: ${name}`, () => {
    const dir = mkdtempSync(join(tmpdir(), 'whisperwell-'))
    mkdirSync(join(dir, file.split('/')[0]))
    writeFileSync(join(dir, file), line)
    const r = run('check-ui.mjs', dir)
    assert.equal(r.status, status, r.stderr)
  })
}

for (const [name, packages, status] of [
  ['a tool that a shipped package can optionally use passes', { 'node_modules/x': { license: 'MIT', peerDependencies: { tool: '1' }, peerDependenciesMeta: { tool: { optional: true } } }, 'node_modules/tool': { license: 'MPL-2.0', optional: true } }, 0],
  ['a dependency of a shipped package counts as shipped', { 'node_modules/x': { license: 'MIT', dependencies: { '@s/y': '1' } }, 'node_modules/@s/y': { license: 'MPL-2.0' } }, 1],
  ['a nested dependency counts as shipped', { 'node_modules/x': { license: 'MIT', dependencies: { y: '1' } }, 'node_modules/y': { license: 'MIT' }, 'node_modules/x/node_modules/y': { license: 'MPL-2.0' } }, 1],
]) {
  test(`licence check: ${name}`, () => {
    const file = join(mkdtempSync(join(tmpdir(), 'whisperwell-')), 'package-lock.json')
    writeFileSync(file, JSON.stringify({ packages: { '': { dependencies: { x: '1' } }, ...packages } }))
    const r = run('check-licenses.mjs', file)
    assert.equal(r.status, status, r.stderr)
  })
}

test('optional translations report gaps and changed English', () => {
  const r = locales({
    'locales/languages.json': JSON.stringify(['en', 'ja'].map(code => ({ code, name: code, dir: 'ltr', required: code === 'en' }))),
    'locales/en.json': '{"a":"New wording","b":"Another message"}',
    'locales/ja.json': '{"a":"Translated"}',
    'locales/source/ja.json': '{"a":"old"}',
  })
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.stdout, /1 missing, 1 outdated/)
})

test('Thai sentences end without a mark', () => {
  const check = (text) => locales({ 'locales/en.json': '{"a":"Saved."}', 'locales/th.json': JSON.stringify({ a: text }) })
  assert.equal(check('บันทึกแล้ว').status, 0)
  assert.match(check('บันทึกแล้ว.').stderr, /punctuation/)
})

test('Greek questions end with a semicolon', () => {
  const check = (text) => locales({ 'locales/en.json': '{"a":"Delete it?"}', 'locales/el.json': JSON.stringify({ a: text }) })
  assert.equal(check('Να διαγραφεί;').status, 0)
  for (const text of ['Να διαγραφεί?', 'Να διαγραφεί']) assert.notEqual(check(text).status, 0)
})

test('notes must cover ambiguous words and refer to real keys', () => {
  const r = locales({ 'locales/en.json': '{"a":"Open"}', 'locales/notes.json': '{"b":"Opens a file"}' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /"a" needs a note/)
  assert.match(r.stderr, /"b" is not in en/)
})

for (const [code, message] of [['pl', 'a | b | c'], ['sl', 'a | b | c | d'], ['ja', 'a']]) {
  test(`checks every form for ${code}`, () => {
    const check = (text) => locales({ 'locales/en.json': '{"a":"{count} item | {count} items"}',
      [`locales/${code}.json`]: JSON.stringify({ a: text }) })
    const translated = message.replace(/[a-d]/g, '{count} $&')
    assert.equal(check(translated).status, 0)
    assert.match(check(translated + ' | {count} more').stderr, /forms/)
    assert.match(check(translated.replace('{count} ', '')).stderr, /placeholders/)
  })
}
