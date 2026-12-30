import { ref } from 'vue'
import { zulip } from '../api/zulip'
import type { Value } from './groups'

/** The names of people in settings, which have only their numbers. */
export function useNames() {
  const names = ref<Record<number, string>>({})
  async function learn(values: readonly Value[]) {
    const ids = [...new Set(values.flatMap((v) => (typeof v === 'number' ? [] : v.direct_members)))].filter((id) => !names.value[id])
    if (!ids.length) return
    try {
      const { members } = await zulip('get', '/users', { values: { user_ids: ids } })
      names.value = { ...names.value, ...Object.fromEntries((members ?? []).map((m) => [m.user_id, m.full_name])) }
    } catch {
      // The numbers stay.
    }
  }
  return { names, learn }
}
