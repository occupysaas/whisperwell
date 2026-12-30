import { expect, test } from 'vitest'
import requests from '../../internal/zulipapi/testdata/requests.json'
import { operations, problem } from './contract.ts'
import { answerTo, handle } from './server.ts'

test.each(operations.map((o) => [o.id, o] as const))('the answer of %s matches the contract', (_, operation) => {
  expect(problem(operation.answer, answerTo(operation, {}))).toBeUndefined()
})

const site = 'http://localhost'
const send = (method: string, path: string, text: string) => handle(method === 'GET'
  ? new Request(`${site}/json${path}?${text}`)
  : new Request(`${site}/json${path}`, { method, body: new URLSearchParams(text) }))

test.each(requests)('takes the same requests as the server: $sent', async ({ method, path, sent }) => {
  const response = await send(method, path, sent)
  expect([response.status, await response.json()]).toEqual([200, expect.objectContaining({ result: 'success' })])
})

test('refuses what the contract refuses', async () => {
  for (const [method, path, text, status, code] of [
    ['GET', '/nothing', '', 404, 'NOT_SUPPORTED'],
    ['POST', '/messages', 'type=direct&to=[9]', 400, 'REQUEST_VARIABLE_MISSING'],
    ['POST', '/messages', 'type=letter&to=[9]&content=a', 400, 'BAD_REQUEST'],
    ['GET', '/messages', 'num_before=many', 400, 'BAD_REQUEST'],
    ['GET', '/server_settings', '', 404, 'BAD_REQUEST'],
    ['POST', '/users/me/api_key/regenerate', '', 404, 'NOT_SUPPORTED'],
  ] as const) {
    const response = await send(method, path, text)
    expect([response.status, (await response.json()).code]).toEqual([status, code])
  }
})

test('names values that it does not know', async () => {
  const response = await handle(new Request(`${site}/api/v1/server_settings?b=1&a=1&client=x`))
  expect(await response.json()).toMatchObject({ zulip_version: '13.5', ignored_parameters_unsupported: ['a', 'b'] })
})
