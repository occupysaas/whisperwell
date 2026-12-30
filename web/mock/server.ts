// Answers Zulip's API without a server: it checks each request against the
// contract and gives the example from Zulip's description. Items add real
// behavior in `behavior`.
import examples from './examples.json' with { type: 'json' }
import serverSettings from './server_settings.json' with { type: 'json' }
import { type Field, type MockOperation, operations, problem } from './contract.ts'

type Values = Record<string, unknown>
const behavior: Record<string, (values: Values) => object> = {
  'get-server-settings': () => serverSettings,
}

const fail = (status: number, code: string, msg: string, data = {}) => Response.json({ result: 'error', msg, code, ...data }, { status })

function read(field: Field, text: string): unknown {
  const isText = !problem(field.schema, text)
  if (isText && !field.json && !['true', 'false'].includes(text)) return text
  try {
    const value: unknown = JSON.parse(text)
    if (!problem(field.schema, value)) return value
  } catch { /* text without quotes */ }
  return text
}

export function answerTo(operation: MockOperation, values: Values): object {
  return behavior[operation.id]?.(values) ?? (examples as Record<string, object>)[operation.id] ?? { result: 'success', msg: '' }
}

export async function handle(request: Request): Promise<Response> {
  const url = new URL(request.url)
  const path = url.pathname.replace(/^\/(api\/v1|json)(?=\/)/, '')
  const operation = operations.find((o) => o.method === request.method && o.pattern.test(path))
  if (operation && url.pathname.startsWith('/json/') && !operation.session) {
    return operation.anyone ? fail(404, 'BAD_REQUEST', 'There is nothing at this address.') : fail(404, 'NOT_SUPPORTED', `Not with a session: ${operation.id}`)
  }
  if (!operation) return fail(404, 'NOT_SUPPORTED', `The contract has no operation ${request.method} ${url.pathname}`)

  const sent = new Map<string, FormDataEntryValue>(url.searchParams)
  if (request.method !== 'GET' && request.headers.get('Content-Type')) {
    for (const [name, value] of await request.formData()) sent.set(name, value)
  }
  const values: Values = {}
  for (const [name, field] of Object.entries(operation.fields)) {
    const value = sent.get(name)
    if (value === undefined) {
      if (field.required) return fail(400, 'REQUEST_VARIABLE_MISSING', `Missing '${name}' argument`, { var_name: name })
      continue
    }
    values[name] = typeof value === 'string' ? read(field, value) : value
    const wrong = typeof value === 'string' && problem(field.schema, values[name], name)
    if (wrong) return fail(400, 'BAD_REQUEST', wrong)
  }
  const ignored = [...sent.keys()].filter((name) => !operation.fields[name] && name !== 'client').sort()
  return Response.json({ ...answerTo(operation, values), ...(ignored.length && { ignored_parameters_unsupported: ignored }) })
}
