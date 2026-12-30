import createClient from 'openapi-fetch'
import type { components, paths } from './schema'

/** Calls Whisperwell's API. Paths, parameters and results are typed by the contract. */
export const api = createClient<paths>({ baseUrl: globalThis.location?.origin })

/** The shapes in the API contract, for example Schemas['Person']. */
export type Schemas = components['schemas']
