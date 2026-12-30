// Reads the API contract, and checks values against its schemas.
import contract from '../../api/openapi.json' with { type: 'json' }

export interface Schema {
  $ref?: string
  type?: string
  nullable?: boolean
  enum?: unknown[]
  properties?: Record<string, Schema>
  required?: string[]
  additionalProperties?: boolean | Schema
  items?: Schema
  oneOf?: Schema[]
  anyOf?: Schema[]
  allOf?: Schema[]
}
interface Media { schema: Schema; encoding?: Record<string, { contentType?: string }> }
interface Parameter { $ref?: string; name: string; in: string; required?: boolean; schema?: Schema; content?: Record<string, Media> }
interface Operation {
  operationId: string
  parameters?: Parameter[]
  requestBody?: { $ref?: string; content?: Record<string, Media> }
  responses: Record<string, { content?: Record<string, Media> }>
  security: unknown[]
  'x-whisperwell-session': boolean
  'x-whisperwell-slashes'?: boolean
}

export interface Field { schema: Schema; json: boolean; required: boolean }
export interface MockOperation { id: string; method: string; pattern: RegExp; literals: number; fields: Record<string, Field>; answer: Schema; anyone: boolean; session: boolean }

function resolve<T extends { $ref?: string }>(node: T): T {
  if (!node.$ref) return node
  const [, , kind, name] = node.$ref.split('/')
  return resolve((contract.components as unknown as Record<string, Record<string, T>>)[kind!]![name!]!)
}

function formFields(media: Media): [string, Field][] {
  const parts = (s: Schema): Schema[] => { const r = resolve(s); return r.allOf ? r.allOf.flatMap(parts) : [r] }
  const all = parts(media.schema)
  const required = new Set(all.flatMap((s) => s.required ?? []))
  return all.flatMap((s) => Object.entries(s.properties ?? {})).map(([name, schema]) => [name, { schema, json: media.encoding?.[name]?.contentType === 'application/json', required: required.has(name) }])
}

export const operations: MockOperation[] = Object.entries(contract.paths as unknown as Record<string, Record<string, Operation>>)
  .filter(([path]) => path.startsWith('/api/v1/'))
  .flatMap(([path, methods]) => Object.entries(methods).map(([method, op]) => {
    const parameters = (op.parameters ?? []).map(resolve)
    const fields: [string, Field][] = parameters.filter((p) => p.in === 'query').map((p) => {
      const media = p.content?.['application/json']
      return [p.name, { schema: (media?.schema ?? p.schema)!, json: !!media, required: !!p.required }]
    })
    for (const media of Object.values(op.requestBody ? resolve(op.requestBody).content ?? {} : {})) fields.push(...formFields(media))
    const pattern = path.slice('/api/v1'.length).replace(/[.]/g, '\\.').replace(/\{(\w+)\}/g, (_, name) => {
      const schema = parameters.find((p) => p.in === 'path' && p.name === name)?.schema
      if (schema && resolve(schema).type === 'integer') return '\\d+'
      return op['x-whisperwell-slashes'] && path.endsWith(`{${name}}`) ? '.+' : '[^/]+'
    })
    return {
      id: op.operationId, method: method.toUpperCase(), pattern: new RegExp(`^${pattern}$`),
      // Fixed parts win over numbers, and numbers over any text.
      literals: path.split('/').reduce((n, part) => n * 3 + (part.startsWith('{') ? (pattern.includes('\\d+') ? 1 : 0) : 2), 0),
      anyone: !op.security.length, session: op['x-whisperwell-session'], fields: Object.fromEntries(fields), answer: op.responses['200']!.content!['application/json']!.schema,
    }
  }))
  .sort((a, b) => b.literals - a.literals)

const typeOf = (value: unknown) => value === null ? 'null' : Array.isArray(value) ? 'array' : Number.isInteger(value) ? 'integer' : typeof value

/** Says what is wrong with value, or returns undefined. */
export function problem(schema: Schema, value: unknown, at = 'value'): string | undefined {
  schema = resolve(schema)
  if (value === null && schema.nullable) return undefined
  if (schema.allOf) {
    // Zulip's closed objects name the fields of the others too, so each part can be checked alone.
    for (const part of schema.allOf) { const wrong = problem(part, value, at); if (wrong) return wrong }
  }
  const choices = schema.oneOf ?? schema.anyOf
  if (choices) {
    const wrong = choices.map((part) => problem(part, value, at))
    if (wrong.every(Boolean)) return wrong.length === 1 ? wrong[0] : `${at} fits none of its ${wrong.length} forms (${wrong[0]})`
  }
  const type = typeOf(value)
  if (schema.type && schema.type !== type && !(schema.type === 'number' && type === 'integer')) return `${at} is ${type}, not ${schema.type}`
  if (schema.enum && !schema.enum.includes(value)) return `${at} is ${JSON.stringify(value)}, not one of ${JSON.stringify(schema.enum)}`
  if (type === 'array' && schema.items) {
    for (const [i, item] of (value as unknown[]).entries()) { const wrong = problem(schema.items, item, `${at}[${i}]`); if (wrong) return wrong }
  }
  if (type === 'object') {
    const object = value as Record<string, unknown>
    for (const name of schema.required ?? []) if (!(name in object)) return `${at} has no ${name}`
    for (const [name, item] of Object.entries(object)) {
      const known = schema.properties?.[name]
      const wrong = known ? problem(known, item, `${at}.${name}`)
        : schema.additionalProperties === false ? `${at} has an unknown ${name}`
          : typeof schema.additionalProperties === 'object' ? problem(schema.additionalProperties, item, `${at}.${name}`) : undefined
      if (wrong) return wrong
    }
  }
  return undefined
}
