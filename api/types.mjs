// Writes the web app's types from openapi.json.
import { readFileSync, writeFileSync } from 'node:fs'
import openapiTS, { astToString, COMMENT_HEADER } from 'openapi-typescript'

const contract = JSON.parse(readFileSync(new URL('openapi.json', import.meta.url), 'utf8'))
// The generator takes a value that travels as JSON in the address for text. The
// types are about the value itself: zulip() in web/src/api/zulip.ts encodes it.
for (const methods of Object.values(contract.paths)) {
  for (const op of Object.values(methods)) {
    for (const p of op.parameters ?? []) {
      if (!p.content) continue
      p.schema = p.content['application/json'].schema
      delete p.content
    }
  }
}
writeFileSync(new URL('../web/src/api/schema.d.ts', import.meta.url), COMMENT_HEADER + astToString(await openapiTS(contract)))
