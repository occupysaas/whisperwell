// Writes everything that is generated from the API contract's sources:
//   openapi.json                          the contract: our own operations, and Zulip's that 0.1.0 needs
//   ../internal/zulipapi/operations.json  how each of Zulip's operations is called, for the server
//   ../web/src/api/sending.json           what the web app must know to send requests
//   ../web/mock/examples.json             Zulip's example answers, for the mock server
//   ../docs/compat/coverage.md            what is built, planned and left out
// Its sources are upstream/zulip.yaml (Zulip's, unchanged), operations.json,
// overlay.json (operations and fields that Zulip's file lacks) and
// whisperwell.json (our own operations). Usage: npm run extract
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { STATUS_CODES } from 'node:http'
import { dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parse } from 'yaml'

const here = (name) => new URL(name, import.meta.url)
const text = (name) => readFileSync(here(name), 'utf8')
const read = (name) => JSON.parse(text(name))
const commit = '64fa112d55f151116fdddbfc2d11c62925195c46'
const upstream = text('upstream/zulip.yaml')
if (createHash('sha256').update(upstream).digest('hex') !== '79e87d39b91e2c7247373c4b7fb46c54502d8e040d40319db8d77f072a5ee736') {
  throw new Error('upstream/zulip.yaml is not the pinned file. See docs/upstream.md.')
}
const zulip = parse(upstream, { maxAliasCount: -1 })
const wanted = read('operations.json')
const overlay = read('overlay.json')
const own = read('whisperwell.json')

// Names that both Zulip and we use for different things. Zulip's gets the new
// name. A clash that isn't listed stops the script.
for (const [from, to] of Object.entries(overlay.renameSchemas)) {
  const all = zulip.components.schemas
  if (!all[from] || !own.components.schemas[from]) throw new Error(`${from} no longer needs a new name`)
  if (all[to] || own.components.schemas[to]) throw new Error(`schema ${to} exists twice`)
  all[to] = all[from]
  delete all[from]
}
// Our own fields in Zulip's objects.
for (const [name, properties] of Object.entries(overlay.schemaProperties)) Object.assign(zulip.components.schemas[name].properties, properties)
const seen = new Set()
;(function renameRefs(node) {
  if (!node || typeof node !== 'object' || seen.has(node)) return
  seen.add(node)
  const name = typeof node.$ref === 'string' && node.$ref.match(/^#\/components\/schemas\/(.+)$/)?.[1]
  if (name && overlay.renameSchemas[name]) node.$ref = `#/components/schemas/${overlay.renameSchemas[name]}`
  Object.values(node).forEach(renameRefs)
})(zulip)

// Objects whose keys are names chosen by the API. Their keys are never keywords.
const nameMaps = new Set(['properties', 'schemas', 'responses', 'content', 'headers', 'patternProperties', 'parameters', 'requestBodies', 'encoding'])
const prose = new Set(['description', 'summary', 'example', 'examples', 'title', 'externalDocs', 'tags', 'security', 'deprecated'])
function strip(node, isNameMap = false) {
  if (Array.isArray(node)) return node.map((n) => strip(n))
  if (node === null || typeof node !== 'object') return node
  const out = {}
  for (const [key, value] of Object.entries(node)) {
    if (!isNameMap && (prose.has(key) || key.startsWith('x-'))) continue
    out[key] = strip(value, !isNameMap && nameMaps.has(key))
  }
  return out
}

function resolve(node) {
  if (!node?.$ref) return node
  const [, , kind, name] = node.$ref.split('/')
  const found = (kind === 'schemas' && overlay.schemas[name]) || zulip.components[kind]?.[name]
  if (!found) throw new Error(`missing component ${node.$ref}`)
  return found
}

// Zulip writes an answer as its common fields plus an object that names them
// again without a type. One object with all of them is the same, and gives
// useful types.
function flatten(schema) {
  if (!schema.allOf) return schema
  const parts = schema.allOf.map((s) => flatten(resolve(s)))
  if (!parts.every((p) => p.type === 'object' || p.properties)) return schema
  const properties = {}
  for (const part of parts) {
    for (const [name, value] of Object.entries(part.properties ?? {})) {
      if (Object.keys(value).length || !properties[name]) properties[name] = value
    }
  }
  const required = [...new Set(parts.flatMap((p) => p.required ?? []))]
  const last = parts.at(-1).additionalProperties
  return { type: 'object', ...(last !== undefined && { additionalProperties: last }), ...(required.length && { required }), properties }
}

const pascal = (id) => id.split(/[-_]/).map((w) => w[0].toUpperCase() + w.slice(1)).join('')
const schemas = { ...strip(zulip.components.schemas, true) }
const addSchema = (name, schema) => {
  if (schemas[name]) throw new Error(`schema ${name} exists twice`)
  schemas[name] = schema
}
for (const [name, schema] of Object.entries(overlay.schemas)) addSchema(name, schema)
for (const [name, schema] of Object.entries(own.components.schemas)) addSchema(name, schema)

const methods = ['get', 'post', 'put', 'patch', 'delete']
const upstreamOperations = new Map()
for (const [path, shared] of Object.entries(zulip.paths)) {
  for (const method of methods) if (shared[method]) upstreamOperations.set(`${method.toUpperCase()} ${path}`, { path, method, shared, op: shared[method] })
}
for (const name of upstreamOperations.keys()) if (!wanted[name]) throw new Error(`${name} is not in operations.json`)
for (const [path, item] of Object.entries(overlay.paths)) {
  for (const method of methods) {
    if (!item[method]) continue
    const name = `${method.toUpperCase()} ${path}`
    if (upstreamOperations.has(name)) throw new Error(`${name} is upstream already`)
    if (!wanted[name]) throw new Error(`${name} is not in operations.json`)
    upstreamOperations.set(name, { path, method, shared: item, op: item[method], added: true })
  }
}

// The JSON types that a value may have. An empty list means any.
function types(schema) {
  schema = resolve(schema)
  if (!schema) return []
  const parts = schema.oneOf ?? schema.anyOf ?? schema.allOf
  const own = parts ? parts.map(types) : [schema.type ? [schema.type] : []]
  if (own.some((t) => !t.length)) return []
  return [...new Set([...own.flat(), ...(schema.nullable ? ['null'] : [])])].sort()
}

// Zulip's routes let these contain slashes: <path:…> in zproject/urls.py.
const withSlashes = ['{filename}', '{fragment}', '{emoji_name}']
const rest = (path) => withSlashes.some((name) => path.endsWith(`/${name}`)) && { rest: true }

const ids = new Set(Object.values(own.paths).flatMap((m) => Object.values(m).map((o) => o.operationId)))
const paths = structuredClone(own.paths)
const calls = []
const examples = {}
const coverage = []
const isJSON = (content) => content && 'application/json' in content

for (const [name, entry] of Object.entries(wanted)) {
  const found = upstreamOperations.get(name)
  if (!found) throw new Error(`Zulip has no operation ${name}`)
  const { path, method, shared, op, added } = found
  if ((op.operationId ?? undefined) !== entry.id) throw new Error(`${name} is called ${op.operationId}, not ${entry.id}`)
  if (!entry.items === !entry.leftOut) throw new Error(`${name} needs either items or leftOut`)
  const parameters = [...(shared.parameters ?? []), ...(op.parameters ?? [])].map(resolve)
  const numbers = parameters.filter((p) => p.in === 'path' && resolve(p.schema)?.type === 'integer').map((p) => p.name)
  coverage.push({ name, entry, added })
  if (entry.leftOut) {
    // Entries that only document something have no address.
    if (entry.leftOut !== 'only documents something') calls.push({ method: method.toUpperCase(), path, ...rest(path), leftOut: true, ...(numbers.length && { numbers }) })
    continue
  }
  const who = entry.who ?? 'both'
  if (!['anyone', 'key', 'both'].includes(who)) throw new Error(`${name}: who is ${who}`)
  if (ids.has(entry.id)) throw new Error(`${entry.id} exists twice`)
  ids.add(entry.id)

  const body = resolve(op.requestBody)?.content ?? {}
  const kinds = Object.keys(body)
  if (kinds.some((k) => !['application/x-www-form-urlencoded', 'multipart/form-data'].includes(k))) throw new Error(`${name}: new kind of body ${kinds}`)
  // Zulip's code requires these, and its description doesn't say so.
  for (const { schema } of overlay.required[entry.id] ? Object.values(body) : []) resolve(schema).required = overlay.required[entry.id]
  const fields = {}
  for (const p of parameters.filter((p) => p.in === 'query')) {
    const schema = resolve(p.schema ?? Object.values(p.content)[0].schema)
    fields[p.name] = { in: 'query', types: types(schema), ...(schema.enum && { enum: schema.enum }), ...(isJSON(p.content) && { json: true }), ...(p.required && { required: true }) }
  }
  for (const [kind, { schema, encoding = {} }] of Object.entries(body)) {
    const form = flatten(resolve(schema))
    for (const [field, value] of Object.entries(form.properties ?? {})) {
      const json = encoding[field]?.contentType === 'application/json'
      const file = resolve(value).format === 'binary'
      fields[field] = { in: kind.startsWith('multipart') ? 'multipart' : 'form', types: types(value), ...(json && { json }), ...(file && { file }), ...(resolve(value).enum && { enum: resolve(value).enum }), ...(form.required?.includes(field) && { required: true }) }
    }
  }
  calls.push({ id: entry.id, method: method.toUpperCase(), path, ...rest(path), who, ...(entry.browser && { browser: true }), items: entry.items, ...(numbers.length && { numbers }), ...(Object.keys(fields).length && { fields }) })

  const out = strip(op)
  if (parameters.length) out.parameters = strip(parameters)
  delete out['x-parameter-description']
  const answer = resolve(op.responses['200']).content?.['application/json']
  if (!answer) throw new Error(`${name} has no answer`)
  const schema = flatten(resolve(answer.schema))
  Object.assign((schema.properties ??= {}), overlay.responseProperties[entry.id])
  const answerName = `${pascal(entry.id)}Response`
  addSchema(answerName, strip(schema))
  const example = answer.schema.example ?? schema.example ?? resolve(answer.schema).example ?? Object.values(answer.examples ?? {})[0]?.value ?? answer.example
    ?? answer.schema.allOf?.map((s) => resolve(s).example).find(Boolean)
  const made = overlay.examples[entry.id]
  if (example && made) throw new Error(`Zulip has an example for ${entry.id} now`)
  if (!example && !made && Object.keys(schema.properties).some((p) => !['result', 'msg', 'ignored_parameters_unsupported'].includes(p))) throw new Error(`${entry.id} needs an example`)
  if (example ?? made) examples[entry.id] = example ?? made
  out.responses = strip(op.responses, true)
  out.responses['200'] = { content: { 'application/json': { schema: { $ref: `#/components/schemas/${answerName}` } } } }
  out.responses['404'] ??= { content: { 'application/json': { schema: { $ref: '#/components/schemas/NotSupportedError' } } } }
  for (const [status, response] of Object.entries(out.responses)) if (!response.$ref) response.description = STATUS_CODES[status] ?? 'Any other status'
  ;(paths[`/api/v1${path}`] ??= {})[method] = {
    ...out,
    security: who === 'anyone' ? [] : [{ basicAuth: [] }],
    // Whether a session may call it, at the same path below /json/.
    'x-whisperwell-session': who === 'both' || !!entry.browser,
    ...(rest(path) && { 'x-whisperwell-slashes': true }),
    'x-source': added ? overlay.paths[path][method]['x-source'] : `zerver/openapi/zulip.yaml (${entry.id}), Zulip commit ${commit}`,
    'x-whisperwell-items': entry.items,
  }
}

// Keep only the components that the chosen operations reach.
const kinds = { schemas, responses: strip(zulip.components.responses, true), parameters: strip(zulip.components.parameters, true), requestBodies: strip(zulip.components.requestBodies, true) }
const kept = {}
function keep(node) {
  if (Array.isArray(node)) return node.forEach(keep)
  if (!node || typeof node !== 'object') return
  for (const [key, value] of Object.entries(node)) {
    if (key !== '$ref' || typeof value !== 'string') {
      keep(value)
      continue
    }
    const [, , kind, name] = value.split('/')
    const component = kinds[kind]?.[name]
    if (!component) throw new Error(`missing component ${value}`)
    if (kind === 'responses') component.description ??= 'Answer'
    if ((kept[kind] ??= {})[name]) continue
    kept[kind][name] = component
    keep(component)
  }
}
keep(paths)
kept.schemas.NotSupportedError = schemas.NotSupportedError

const sorted = (o) => Object.fromEntries(Object.entries(o).sort(([a], [b]) => (a < b ? -1 : 1)))
const write = (name, value) => {
  mkdirSync(dirname(fileURLToPath(here(name))), { recursive: true })
  writeFileSync(here(name), typeof value === 'string' ? value : JSON.stringify(value, null, 2) + '\n')
}
write('openapi.json', {
  openapi: '3.0.3',
  info: {
    title: 'Whisperwell API contract',
    version: '0.1.0',
    description: "Zulip's operations that Whisperwell plans for 0.1.0, and its own. Written by api/extract.mjs; do not edit. Those with x-whisperwell-session also answer below /json/, for a session instead of an API key. Adapted from Zulip: zerver/openapi/zulip.yaml. See NOTICE.",
    license: { name: 'Apache 2.0', url: 'http://www.apache.org/licenses/LICENSE-2.0.html' },
  },
  servers: [{ url: '/' }],
  security: own.security,
  paths: sorted(paths),
  components: { securitySchemes: { ...own.components.securitySchemes, basicAuth: { type: 'http', scheme: 'basic' } }, ...Object.fromEntries(Object.entries(kept).map(([k, v]) => [k, sorted(v)])) },
})
write('../internal/zulipapi/operations.json', calls)
write('../web/mock/examples.json', examples)
// Fields whose text travels as JSON, in quotes. All other text is sent as it is.
const quoted = {}
// Values of other methods than GET that go in the address.
const query = {}
for (const { method, path, fields = {} } of calls) {
  const names = Object.entries(fields).filter(([, f]) => f.json && f.types.includes('string')).map(([name]) => name)
  if (names.length) quoted[`${method} ${path}`] = names
  const inQuery = method === 'GET' ? [] : Object.entries(fields).filter(([, f]) => f.in === 'query').map(([name]) => name)
  if (inQuery.length) query[`${method} ${path}`] = inQuery
}
// Operations that need no session, and have no address for one.
const open = calls.filter((c) => c.who === 'anyone' && !c.browser).map((c) => `${c.method} ${c.path}`)
write('../web/src/api/sending.json', { quoted, query, open })

const built = new Set(readFileSync(here('built.txt'), 'utf8').split('\n').filter((l) => l && !l.startsWith('#')))
for (const id of built) if (!ids.has(id)) throw new Error(`built.txt: no operation ${id}`)
const addresses = { anyone: '`/api/v1` without signing in', key: '`/api/v1` with an API key', both: '`/api/v1` and `/json`' }
const planned = coverage.filter((c) => c.entry.items)
const left = coverage.filter((c) => c.entry.leftOut)
write('../docs/compat/coverage.md', `# Which of Zulip's operations work

Written by \`api/extract.mjs\`. Don't edit it: \`api/built.txt\` says what is built.

Whisperwell follows the API of the Zulip version in [upstream.md](../upstream.md).
${built.size} of the ${planned.length} operations planned so far work. The others, and those left out,
answer 404 with the code \`NOT_SUPPORTED\`.

## Planned

| Operation | Works | Item | Address |
|---|---|---|---|
${planned.map(({ name, entry }) => `| \`${name}\` | ${built.has(entry.id) ? 'yes' : 'not yet'} | ${entry.items.join(', ')} | ${addresses[entry.who ?? 'both']}${entry.browser ? `, \`/json\` for a session ${entry.browser}` : ''} |`).join('\n')}

## Left out

| Operation | Why |
|---|---|
${left.map(({ name, entry }) => `| \`${name}\` | ${entry.leftOut} |`).join('\n')}
`)
console.log(`${planned.length} of Zulip's operations, ${left.length} left out, ${Object.keys(kept.schemas).length} schemas, ${Object.keys(examples).length} examples`)
