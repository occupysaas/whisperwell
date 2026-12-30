import { afterEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { personByEmail } from './invitation'

vi.mock('../api/client', () => ({ api: { GET: vi.fn() } }))

const person = (n: number, emailAddress = `p${n}@example.com`) => ({
  user: { userId: n, displayName: `Person ${n}`, emailAddress, active: true }, administrator: false, oidcLinked: false,
})
type Asked = { params: { query: { startAt: number; maxResults: number } } }
/** Answers with these people, a page at a time, as the server does. */
function serve(all: object[]) {
  vi.mocked(api.GET).mockImplementation((async (_path: string, { params: { query } }: Asked) =>
    ({ data: { values: all.slice(query.startAt, query.startAt + query.maxResults), total: all.length } })) as never)
}

afterEach(() => vi.resetAllMocks())

it('finds the account with exactly this address, whatever the case', async () => {
  serve([person(1, 'amei@example.com'), person(2, 'Mei@Example.com')])
  expect((await personByEmail(' mei@example.COM '))?.user.userId).toBe(2)
  expect(api.GET).toHaveBeenCalledWith('/whisperwell/1/people', { params: { query: { query: 'mei@example.com', startAt: 0, maxResults: 100 } } })
})

it('looks on the next page while longer addresses fill the first', async () => {
  serve([...Array.from({ length: 150 }, (_, n) => person(n, `x${n}mei@example.com`)), person(999, 'mei@example.com')])
  expect((await personByEmail('mei@example.com'))?.user.userId).toBe(999)
  expect(api.GET).toHaveBeenCalledTimes(2)
})

it('finds nobody when the address is unknown or the server fails', async () => {
  serve([person(1)])
  expect(await personByEmail('mei@example.com')).toBeUndefined()
  serve(Array.from({ length: 100 }, (_, n) => person(n)))
  expect(await personByEmail('mei@example.com')).toBeUndefined()
  vi.mocked(api.GET).mockResolvedValue({ data: undefined } as never)
  expect(await personByEmail('mei@example.com')).toBeUndefined()
  vi.mocked(api.GET).mockRejectedValue(new Error())
  expect(await personByEmail('mei@example.com')).toBeUndefined()
})
