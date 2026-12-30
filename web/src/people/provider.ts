import { api } from '../api/client'

/** What the provider that decides about groups is called, or nothing if that isn't known. */
export async function groupsProvider() {
  try {
    const { data } = await api.GET('/whisperwell/1/sign-in-settings')
    return data?.providers.find((p) => p.id === data.groupsProvider)?.name ?? ''
  } catch {
    return ''
  }
}
