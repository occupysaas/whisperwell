import { ZulipError } from '../api/zulip'
import type { Schemas } from '../api/client'

export type Invite = Schemas['Invite']

/** Keeps each address in its own direction inside a sentence. */
const isolate = (text: string) => `\u2068${text}\u2069`

/** What to say after the server refused an invitation, and whether it belongs to
 * the addresses that someone typed. */
export function problemOf(error: unknown): { key: string; addresses: string; field: boolean } {
  const plain = { key: 'invitations.refused', addresses: '', field: false }
  if (!(error instanceof ZulipError)) return { ...plain, key: 'error.connection' }
  if (error.code !== 'INVITATION_FAILED') return plain
  const problems = (Array.isArray(error.data.errors) ? error.data.errors : []) as [string, string, boolean][]
  const listed = (of: typeof problems) => of.map(([address]) => isolate(address)).join(', ')
  if (error.data.daily_limit_reached === true) return { ...plain, key: 'invitations.limit' }
  if (!problems.length) return { ...plain, key: 'invitations.addressesHint', field: true }
  const wrong = problems.filter(([, what]) => what === 'Invalid address.')
  if (wrong.length) return { key: 'invitations.wrong', addresses: listed(wrong), field: true }
  if (problems.some(([, what]) => what.startsWith('Was invited'))) return { key: 'invitations.recent', addresses: listed(problems), field: true }
  return { key: 'invitations.skipped', addresses: listed(problems), field: true }
}
