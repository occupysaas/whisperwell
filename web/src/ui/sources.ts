import { api } from '../api/client'
import type { Search } from './search'

const size = 20

/** For administrators: people to choose from. */
export const people: Search = async (query, signal) => {
  const { data } = await api.GET('/whisperwell/1/people', { signal, params: { query: { query, maxResults: size } } })
  if (!data) throw new Error()
  return {
    options: data.values.map(({ user }) => ({ value: String(user.userId), label: `${user.displayName} (\u2068${user.emailAddress}\u2069)`, name: user.displayName })),
    more: data.total > size,
  }
}
