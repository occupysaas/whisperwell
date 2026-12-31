import { zulip } from '../api/zulip'
import type { useLiveStore } from '../live/live'

/** Changes one of the person's settings, and says whether the server took it. */
export async function setPreference(live: ReturnType<typeof useLiveStore>, name: string, value: boolean | number) {
  const { settings, me } = live
  const before = settings[name]
  settings[name] = value
  try {
    await zulip('patch', '/settings', { values: { [name]: value } })
    return true
  } catch {
    if (me === live.me && live.settings[name] === value) live.settings[name] = before
    return false
  }
}
