import { afterEach, expect, it, vi } from 'vitest'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
  vi.resetModules()
})

/** Another tab: its own copy of the module, with the same storage, locks and channel. */
async function tab() {
  vi.resetModules()
  return (await import('./browser')).chosen
}
class Channel extends EventTarget {
  static all: Channel[] = []
  constructor() { super(); Channel.all.push(this) }
  postMessage(data: string) { for (const one of Channel.all) if (one !== this) one.dispatchEvent(new MessageEvent('message', { data })) }
}
function tabs() {
  vi.useFakeTimers()
  localStorage.clear()
  Channel.all = []
  vi.stubGlobal('BroadcastChannel', Channel)
  vi.stubGlobal('navigator', { locks: { request: async (_: string, run: () => boolean) => run() } })
  return vi.spyOn(document, 'hasFocus').mockReturnValue(false)
}

it('lets one tab tell, also if another one is very late', async () => {
  tabs()
  const [one, other] = [await tab(), await tab()]
  const both = Promise.all([one(5), other(5)])
  await vi.advanceTimersByTimeAsync(300)
  expect((await both).filter(Boolean)).toHaveLength(1)
  await vi.advanceTimersByTimeAsync(3_600_000)
  const late = other(5)
  await vi.advanceTimersByTimeAsync(300)
  await expect(late).resolves.toBe(false)
})

it('leaves it to the tab in use, even before that one has the message', async () => {
  const focused = tabs()
  const [one, used] = [await tab(), await tab()]
  const early = one(5)
  // The question came while the other tab had the focus.
  focused.mockReturnValue(true)
  Channel.all[1]!.dispatchEvent(new MessageEvent('message', { data: 'who' }))
  focused.mockReturnValue(false)
  await vi.advanceTimersByTimeAsync(300)
  await expect(early).resolves.toBe(false)
  focused.mockReturnValue(true)
  await expect(used(5)).resolves.toBe(true)
})

it('knows when a page can’t show any', async () => {
  vi.stubGlobal('isSecureContext', true)
  vi.stubGlobal('Notification', Object.assign(function () { throw new TypeError('Illegal constructor') }, { permission: 'default' }))
  const { permission, readPermission, show } = await import('./browser')
  readPermission()
  expect(permission.value).toBe('none')
  expect(show('Hi', {}, () => {})).toBeUndefined()
})
