// Writes api/slack/contract.json from Slack's MIT-licensed sources and api/slack/choice.json.
// Usage: node slack.mjs NODE_SLACK_SDK SLACK_API_SPECS, two clones at the commits in docs/upstream.md.
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import ts from 'typescript'

const [sdk, specs] = process.argv.slice(2).map((p) => resolve(p))
if (!specs) throw new Error('usage: node slack.mjs NODE_SLACK_SDK SLACK_API_SPECS')
const commit = (at) => execFileSync('git', ['-C', at, 'rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const old = JSON.parse(readFileSync(`${specs}/web-api/slack_web_openapi_v2.json`, 'utf8'))
const choice = JSON.parse(readFileSync(new URL('slack/choice.json', import.meta.url), 'utf8'))

const src = `${sdk}/packages/web-api/src`
const methods = {}
const calls = /bindApiCall(?:WithOptionalArgument)?<\s*(\w+),\s*(\w+)\s*>\(\s*this,\s*'([^']+)'/g
for (const [, args, answer, name] of readFileSync(`${src}/methods.ts`, 'utf8').matchAll(calls)) methods[name] = { args, answer }

const roots = [`${src}/types/request/index.ts`, `${src}/types/response/index.ts`]
const program = ts.createProgram(roots, {
  strict: true, noEmit: true, skipLibCheck: true, types: [],
  target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, moduleResolution: ts.ModuleResolutionKind.Bundler,
  paths: { '@slack/types': [`${sdk}/packages/types/src/index.ts`] },
})
const checker = program.getTypeChecker()
const exported = {}
for (const root of roots) {
  for (const s of checker.getExportsOfModule(checker.getSymbolAtLocation(program.getSourceFile(root)))) {
    exported[s.name] = s.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(s) : s
  }
}
const typeOf = (name) => {
  if (!exported[name]) throw new Error(`the SDK has no type ${name}`)
  return checker.getDeclaredTypeOfSymbol(exported[name])
}
const parts = (t) => (t.isUnion() ? t.types : [t])
const has = (t, flag) => (t.flags & flag) !== 0
const nothing = ts.TypeFlags.Undefined | ts.TypeFlags.Null
const real = (t) => parts(t).filter((p) => !has(p, nothing))

// kind is how an argument arrives: lists and objects are JSON, and everything can be a text in a form.
function kind(types) {
  const all = new Set(types.flatMap(real).map((t) =>
    has(t, ts.TypeFlags.StringLike) ? 'string' : has(t, ts.TypeFlags.NumberLike) ? 'number' : has(t, ts.TypeFlags.BooleanLike) ? 'boolean'
      : has(t, ts.TypeFlags.Any | ts.TypeFlags.Unknown) ? 'any' : 'json'))
  return [...all].sort().join(' or ')
}

function argumentsOf(name) {
  const ways = real(typeOf(name)).filter((t) => !has(t, ts.TypeFlags.Any))
  const out = {}
  for (const way of ways) {
    for (const p of checker.getPropertiesOfType(way)) {
      const type = checker.getTypeOfSymbol(p)
      if (p.name === 'token' || real(type).length === 0 || has(type, ts.TypeFlags.Never)) continue
      const one = (out[p.name] ??= { types: [], ways: 0 })
      one.types.push(type)
      if (!(p.flags & ts.SymbolFlags.Optional)) one.ways++
    }
  }
  const always = new Set(Object.keys(out).filter((n) => out[n].ways === ways.length))
  const named = Object.fromEntries(Object.entries(out).sort(([a], [b]) => (a < b ? -1 : 1)).map(([n, a]) => {
    const values = a.types.flatMap(real)
    const fixed = values.length > 0 && values.every((v) => v.isStringLiteral()) ? [...new Set(values.map((v) => v.value))].sort() : undefined
    return [n, { type: kind(a.types), required: always.has(n) || undefined, values: fixed }]
  }))
  // Some methods take one thing or another, such as text or blocks.
  const needs = ways.map((way) => checker.getPropertiesOfType(way)
    .filter((p) => named[p.name] && !always.has(p.name) && !(p.flags & ts.SymbolFlags.Optional)).map((p) => p.name).sort())
  const least = needs.filter((a, n) => !needs.some((b, m) => m !== n && b.every((x) => a.includes(x)) && (b.length < a.length || m < n)))
  return { named, oneOf: least.some((n) => n.length === 0) || least.length === 0 ? undefined : least.sort((a, b) => (a.join() < b.join() ? -1 : 1)) }
}

// withExample adds the fields that an example of 2021 has and the SDK's types lack.
function withExample(known, example) {
  if (Array.isArray(example)) {
    if (known === undefined) known = ['any']
    return Array.isArray(known) ? [example.reduce((k, one) => withExample(k === 'any' ? undefined : k, one), known[0])] : known
  }
  if (example === null || typeof example !== 'object') return known ?? (example === null ? 'any' : typeof example)
  if (known !== undefined && (typeof known !== 'object' || Array.isArray(known)) || known?.['*']) return known
  // An object whose fields are identifiers or names of emoji is a list of a kind.
  if (known === undefined && Object.keys(example).some((n) => /^[A-Z0-9]{6,}$/.test(n))) return 'any'
  const all = { ...known }
  for (const [name, value] of Object.entries(example)) all[name] = opaque.test(name) ? 'any' : withExample(all[name], value)
  return Object.fromEntries(Object.entries(all).sort(([a], [b]) => (a < b ? -1 : 1)))
}

// shape is an answer: an object of its fields, a list with the shape of what is in it, or the
// name of a type. What the app sent itself, and what we'll never have, isn't described.
const opaque = /^(.*blocks|attachments|previous_message|root|assistant_app_thread|agent_session|view|room|canvas|list_.*|tabs)$/
function shape(type, inside = []) {
  const all = real(type)
  const names = kind([type])
  if (!names.includes('json')) return names || 'any'
  const t = all.find((one) => has(one, ts.TypeFlags.Object | ts.TypeFlags.Intersection))
  if (!t || all.length > 1 && names !== 'json' || inside.includes(t) || inside.length > 6) return 'any'
  const element = checker.isArrayType(t) && checker.getTypeArguments(t)[0]
  if (element) return [shape(element, [...inside, t])]
  const fields = checker.getPropertiesOfType(t)
  if (fields.length === 0) {
    const each = checker.getIndexTypeOfType(t, ts.IndexKind.String)
    return each ? { '*': shape(each, [...inside, t]) } : 'any'
  }
  return Object.fromEntries(fields.map((p) => p.name).sort().map((name) => {
    const p = fields.find((f) => f.name === name)
    return [name, opaque.test(name) ? 'any' : shape(checker.getTypeOfSymbol(p), [...inside, t])]
  }))
}

// lines is JSON with a line for each part of a method, so that a change can be read.
function lines(value, depth = 0) {
  if (depth > 3 || value === null || typeof value !== 'object' || Array.isArray(value) || Object.keys(value).length === 0) return JSON.stringify(value)
  const tab = '\t'.repeat(depth)
  return `{\n${Object.entries(value).filter(([, v]) => v !== undefined).map(([k, v]) => `${tab}\t${JSON.stringify(k)}: ${lines(v, depth + 1)}`).join(',\n')}\n${tab}}`
}

const out = { about: 'Made by api/slack.mjs. Don\'t edit it.', sources: { 'node-slack-sdk': commit(sdk), 'slack-api-specs': commit(specs) }, methods: {} }
for (const step of ['S2', 'S3', 'S4']) {
  for (const [name, more] of Object.entries(choice[step])) {
    const now = methods[name]
    if (!now) throw new Error(`the SDK has no method ${name}`)
    const before = Object.values(old.paths[`/${name}`] ?? {})[0]
    const said = before?.parameters?.find((p) => p.name === 'token')?.description ?? ''
    const scopes = more.scopes ?? [...said.matchAll(/`([a-z.]+:[a-z.:]+)`/g)].map((m) => m[1])
    if (!more.scopes && scopes.length === 0) throw new Error(`${name}: write its scopes in choice.json`)
    const wrong = [...(before?.responses?.default?.schema?.properties?.error?.enum ?? [])]
    const examples = Object.values(before?.responses ?? {}).flatMap((r) => Object.values(r.examples ?? {}))
    wrong.push(...examples.filter((e) => e.ok === false && /^[a-z_]+$/.test(e.error)).map((e) => e.error))
    const answer = examples.filter((e) => e.ok).reduce(withExample, shape(typeOf(now.answer)))
    const { named, oneOf } = argumentsOf(now.args)
    for (const same of ['ok', 'error', 'needed', 'provided', 'warning', 'response_metadata']) delete answer[same]
    out.methods[name] = {
      step, source: before ? 'node-slack-sdk, slack-api-specs' : 'node-slack-sdk', scopes, arguments: named, oneOf,
      answer, errors: [...new Set(wrong)].sort(),
    }
  }
}
out.methods = Object.fromEntries(Object.entries(out.methods).sort(([a], [b]) => (a < b ? -1 : 1)))
writeFileSync(new URL('slack/contract.json', import.meta.url), lines(out) + '\n')
