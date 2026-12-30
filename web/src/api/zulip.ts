import quoted from './quoted.json'
import type { paths } from './schema'

type Address = keyof { [P in keyof paths as P extends `/api/v1${infer A}` ? A : never]: true }
type Methods<A extends Address> = { [M in keyof paths[`/api/v1${A}`]]: M extends 'parameters' ? never : paths[`/api/v1${A}`][M] extends { responses: unknown } ? M : never }[keyof paths[`/api/v1${A}`]]
type Operation<A extends Address, M> = M extends keyof paths[`/api/v1${A}`] ? paths[`/api/v1${A}`][M] : never
type Form<O> = O extends { requestBody?: infer B } ? ([NonNullable<B>] extends [never] ? unknown : NonNullable<B> extends { content: infer C } ? C[keyof C] : unknown) : unknown
type Query<O> = O extends { parameters: { query?: infer Q } } ? ([NonNullable<Q>] extends [never] ? unknown : NonNullable<Q>) : unknown
type InPath<O> = O extends { parameters: { path: infer P } } ? { path: P } : { path?: never }
type Answer<O> = O extends { responses: { 200: { content: { 'application/json': infer R } } } } ? R : never

/** An answer other than success, with Zulip's code and any other fields it has. */
export class ZulipError extends Error {
  readonly status: number
  readonly code: string
  readonly data: Record<string, unknown>
  constructor(status: number, data: Record<string, unknown>) {
    super(typeof data.msg === 'string' ? data.msg : '')
    this.status = status
    this.code = typeof data.code === 'string' ? data.code : ''
    this.data = data
  }
}

/** Writes values as Zulip expects them: text as it is, and everything else as JSON. */
export function encode(operation: string, values: object): URLSearchParams | FormData {
  const inQuotes = (quoted as Record<string, string[]>)[operation] ?? []
  const all = Object.entries(values).filter(([, value]) => value !== undefined)
  const out = all.some(([, value]) => value instanceof Blob) ? new FormData() : new URLSearchParams()
  for (const [name, value] of all) {
    if (value instanceof Blob) (out as FormData).append(name, value)
    else out.append(name, typeof value === 'string' && !inQuotes.includes(name) ? value : JSON.stringify(value))
  }
  return out
}

/**
 * Calls one of Zulip's operations as the person who is signed in. The contract
 * types it: zulip('post', '/messages', { values: { type: 'direct', … } }).
 */
export async function zulip<A extends Address, M extends Methods<A>>(
  method: M,
  address: A,
  options: { values?: Form<Operation<A, M>> & Query<Operation<A, M>>; signal?: AbortSignal } & InPath<Operation<A, M>>,
): Promise<Answer<Operation<A, M>>> {
  const verb = String(method).toUpperCase()
  const inPath = (options.path ?? {}) as Record<string, unknown>
  let url = `/json${address.replace(/\{(\w+)\}/g, (_, name: string) => encodeURIComponent(String(inPath[name])))}`
  const values = encode(`${verb} ${address}`, options.values ?? {})
  if (verb === 'GET' && String(values)) url += `?${values}`
  const response = await fetch(url, { method: verb, signal: options.signal, body: verb === 'GET' ? undefined : values })
  const answer = await response.json().catch(() => ({})) as Record<string, unknown>
  if (!response.ok || answer.result !== 'success') throw new ZulipError(response.status, answer)
  return answer as Answer<Operation<A, M>>
}
