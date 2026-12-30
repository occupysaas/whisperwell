import { afterEach, expect, test, vi } from 'vitest'
// The server's reader is tested with the same file.
import requests from '../../../internal/zulipapi/testdata/requests.json'
import { encode, zulip, ZulipError } from './zulip'

afterEach(() => vi.unstubAllGlobals())

test.each(requests)('sends $id as Zulip expects it', ({ method, path, values, sent }) => {
  expect(String(encode(`${method} ${path}`, values))).toBe(sent)
})

test('sends a file as it is', async () => {
  const file = new File(['a\0b'], 'Grüße.png')
  const form = encode('POST /user_uploads', { filename: file }) as FormData
  expect(form.get('filename')).toBeInstanceOf(File)
  expect(await (form.get('filename') as File).text()).toBe('a\0b')
})

test('uses the address for sessions', async () => {
  const send = vi.fn(async (_url: string, _init: RequestInit) => Response.json({ result: 'success', msg: '', id: 1 }))
  vi.stubGlobal('fetch', send)
  await zulip('get', '/users/{email}', { path: { email: 'a/b' }, values: { client_gravatar: undefined } })
  expect(send.mock.calls[0]![0]).toBe('/json/users/a%2Fb')
  await zulip('get', '/messages', { values: { num_before: 5, narrow: [{ operator: 'is', operand: 'starred' }] } })
  expect(send.mock.calls[1]![0]).toMatch(/^\/json\/messages\?num_before=5&narrow=%5B/)
  const answer = await zulip('post', '/messages', { values: { type: 'direct', to: [9], content: 'Hi' } })
  expect(answer.id).toBe(1)
  expect(send.mock.calls[2]![0]).toBe('/json/messages')
  expect(String(send.mock.calls[2]![1].body)).toBe('type=direct&to=%5B9%5D&content=Hi')
})

test('follows the contract about where values go', async () => {
  const send = vi.fn(async (_url: string, _init: RequestInit) => Response.json({ result: 'success', msg: '' }))
  vi.stubGlobal('fetch', send)
  await zulip('delete', '/users/{user_id}', { path: { user_id: 9 }, values: { deactivation_notification_comment: 'Bye', actions: { delete_profile: true } } })
  expect(send.mock.calls[0]![0]).toBe('/json/users/9?actions=%7B%22delete_profile%22%3Atrue%7D')
  expect(String(send.mock.calls[0]![1].body)).toBe('deactivation_notification_comment=Bye')
  await zulip('get', '/server_settings', {})
  expect(send.mock.calls[1]![0]).toBe('/api/v1/server_settings')
})

test('the contract types each call', () => {
  const wrong = [
    // @ts-expect-error a number is expected
    () => zulip('get', '/messages', { values: { num_before: 'x' } }),
    // @ts-expect-error there is no such address
    () => zulip('post', '/nothing', {}),
    // @ts-expect-error the address has a value
    () => zulip('get', '/users/{user_id}', {}),
    // @ts-expect-error the content is text
    () => zulip('post', '/messages', { values: { type: 'direct', to: [1], content: 5 } }),
  ]
  expect(wrong).toHaveLength(4)
})

test('gives errors their code and fields', async () => {
  vi.stubGlobal('fetch', async () => Response.json({ result: 'error', msg: 'No', code: 'NOT_SUPPORTED', extra: 1 }, { status: 404 }))
  const error = await zulip('get', '/streams', {}).catch((e: unknown) => e) as ZulipError
  expect(error).toBeInstanceOf(ZulipError)
  expect([error.status, error.code, error.message, error.data.extra]).toEqual([404, 'NOT_SUPPORTED', 'No', 1])
  vi.stubGlobal('fetch', async () => new Response('<html>', { status: 502 }))
  await expect(zulip('get', '/streams', {})).rejects.toMatchObject({ status: 502, code: '' })
})
