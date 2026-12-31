import { afterEach, expect, it, vi } from 'vitest'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
  vi.resetModules()
})

it('lets one tab tell, and the one in use first', async () => {
  vi.useFakeTimers()
  const held = new Set<string>()
  vi.stubGlobal('navigator', { locks: { request: async (name: string, _: object, run: (lock: object | null) => Promise<void>) => {
    if (held.has(name)) return run(null)
    held.add(name)
    await run({})
    held.delete(name)
  } } })
  const { chosen } = await import('./browser')
  const focused = vi.spyOn(document, 'hasFocus').mockReturnValue(false)
  const other = chosen(5)
  focused.mockReturnValue(true)
  await expect(chosen(5)).resolves.toBe(true)
  await vi.advanceTimersByTimeAsync(300)
  await expect(other).resolves.toBe(false)
  await expect(chosen(6)).resolves.toBe(true)
})

it('knows when a page can’t show any', async () => {
  vi.stubGlobal('isSecureContext', true)
  vi.stubGlobal('Notification', Object.assign(function () { throw new TypeError('Illegal constructor') }, { permission: 'default' }))
  const { permission, readPermission, show } = await import('./browser')
  readPermission()
  expect(permission.value).toBe('none')
  expect(show('Hi', {}, () => {})).toBeUndefined()
})
