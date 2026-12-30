import { api } from '../api/client'

/** The groups that a provider manages, and what it is called, or nothing if that isn't known. */
export async function groupsConnected() {
  const { data } = await api.GET('/whisperwell/1/sign-in-settings')
  if (!data) throw new Error()
  return { provider: data.providers.find((p) => p.id === data.groupsProvider)?.name ?? '', groups: data.groups.map((m) => m.groupId) }
}
