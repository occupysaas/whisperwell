// Adapted from Gidora.
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Plugin } from 'vite'
import { handle } from './server.ts'

/** Answers /api/ and /json/ from the mock server, in `npm run dev:mock`. */
export function mockAPI(): Plugin {
  async function answer(req: IncomingMessage, res: ServerResponse, next: (error?: unknown) => void) {
    if (!/^\/(api|json)\//.test(req.url ?? '')) return next()
    try {
      const chunks: Buffer[] = []
      for await (const chunk of req) chunks.push(chunk as Buffer)
      const type = req.headers['content-type']
      const reply = await handle(new Request(`http://${req.headers.host}${req.url}`, {
        method: req.method,
        ...(chunks.length && { body: Buffer.concat(chunks) }),
        headers: type ? { 'Content-Type': type } : {},
      }))
      res.writeHead(reply.status, Object.fromEntries(reply.headers))
      res.end(Buffer.from(await reply.arrayBuffer()))
    } catch (error) {
      next(error)
    }
  }
  return { name: 'whisperwell-mock-api', configureServer: (server) => void server.middlewares.use(answer) }
}
