import { expect, it } from 'vitest'
import { reactive } from 'vue'
import { useSaving } from './saving'

function begin(first: Record<string, unknown>) {
  const asked: { value: unknown; end: (ok: boolean) => void }[] = []
  const saving = useSaving((_, value) => new Promise((resolve, reject) => asked.push({ value, end: (ok) => (ok ? resolve(1) : reject(new Error())) })))
  const values = reactive(first)
  saving.start(values)
  const next = () => new Promise((resolve) => setTimeout(resolve))
  return { ...saving, values, asked, next }
}

it('shows what the server has after two refusals', async () => {
  const s = begin({ clock: false })
  const both = [s.save('clock', true), s.save('clock', false)]
  await s.next()
  expect(s.asked).toHaveLength(1) // one after another
  s.asked[0]!.end(false)
  await s.next()
  s.asked[1]!.end(false)
  expect(await Promise.all(both)).toEqual([false, false])
  expect(s.values.clock).toBe(false)
})

it('keeps what someone else set while it was refused', async () => {
  const s = begin({ limit: 600 })
  const saved = s.save('limit', 3600)
  await s.next()
  s.heard('limit', 3600)
  s.asked[0]!.end(false)
  expect(await saved).toBe(false)
  expect(s.values.limit).toBe(3600)
})

it('leaves the next person alone', async () => {
  const s = begin({ limit: 600 })
  const saved = s.save('limit', 3600)
  await s.next()
  const other = reactive({ limit: 3600 })
  s.start(other)
  s.asked[0]!.end(false)
  await saved
  expect(other.limit).toBe(3600)
})
