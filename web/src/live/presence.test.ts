import { afterEach, expect, it, vi } from 'vitest'
import { reportPresence } from './presence'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('reports only while both switches are on and the session is open', async () => {
  vi.useFakeTimers()
  const send = vi.fn(async () => Response.json({ result: 'success' }))
  vi.stubGlobal('fetch', send)
  const stop = new AbortController()
  const update = reportPresence(stop.signal)
  update(false, true, 60)
  expect(send).not.toHaveBeenCalled()
  update(true, false, 60)
  expect(send).not.toHaveBeenCalled()
  update(true, true, 60)
  expect(send).toHaveBeenCalledWith('/json/users/me/presence', expect.objectContaining({ body: new URLSearchParams('status=active&ping_only=true') }))
  await vi.advanceTimersByTimeAsync(60000)
  expect(send).toHaveBeenCalledTimes(2)
  expect(send).toHaveBeenLastCalledWith('/json/users/me/presence', expect.objectContaining({ body: new URLSearchParams('status=idle&ping_only=true') }))
  // Scrolling a list doesn't bubble, and counts all the same.
  const list = document.body.appendChild(document.createElement('div'))
  await vi.advanceTimersByTimeAsync(59000)
  list.dispatchEvent(new Event('scroll'))
  await vi.advanceTimersByTimeAsync(1000)
  expect(send).toHaveBeenLastCalledWith('/json/users/me/presence', expect.objectContaining({ body: new URLSearchParams('status=active&ping_only=true') }))
  send.mockClear()
  update(false, true, 60)
  await vi.advanceTimersByTimeAsync(60000)
  expect(send).not.toHaveBeenCalled()
  update(true, true, 60)
  stop.abort()
  await vi.advanceTimersByTimeAsync(60000)
  expect(send).toHaveBeenCalledTimes(1)
})
