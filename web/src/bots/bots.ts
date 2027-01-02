import type { Value } from '../people/groups'
import { allows } from '../people/groups'
import type { useLiveStore } from '../live/live'
import { roles } from '../people/roles'

/** A program with an account of its own. */
export interface Bot { user_id: number; full_name: string; email: string; bot_type: number; bot_owner_id: number | null; is_active: boolean; role: number }
/** Zulip's numbers. The others can't be made here. */
export const kinds = { general: 1, webhook: 2, outgoing: 3 } as const
export const kindName = (kind: number) => (kind === kinds.webhook ? 'bots.webhook' : kind === kinds.outgoing ? 'bots.outgoing' : 'bots.general')
/** What a program needs to use a bot, as the server shows it once. Only bots that answer from another server have a token and a secret. */
export interface Secrets { api_key: string; token?: string; signing_secret?: string }
/** What messages to a server look like, by Zulip's numbers. */
export const formats = [{ value: '1', label: 'Zulip' }, { value: '2', label: 'Slack' }] as const

/** The tools whose messages have an address of their own. */
export const tools = [{ value: 'slack_incoming', label: 'bots.slackTool' }, { value: 'github', label: 'GitHub' }, { value: 'gidora', label: 'Gidora' }, { value: 'jira', label: 'Jira' }] as const

/** The kinds of bots that someone may make. Guests can't, whatever the setting says. */
export function mayMake(live: ReturnType<typeof useLiveStore>): number[] {
  if (live.role === roles.guest) return []
  const can = (name: string) => live.realm[name] !== undefined && allows(live.groups, live.realm[name] as Value, live.me)
  const all = can('can_create_bots_group')
  return [...(all || can('can_create_write_only_bots_group') ? [kinds.webhook] : []), ...(all ? [kinds.general, kinds.outgoing] : [])]
}

/** The first part of a bot's address, from its name. Only letters that every program takes. */
export function shortName(name: string) {
  const plain = name.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').slice(0, 30).replace(/^-+|-+$/g, '')
  return plain || 'bot'
}

/** The address that a tool sends its messages to. Without a channel, they go to the bot's owner. */
export function webhookAddress(origin: string, tool: string, key: string, channel: string, topic: string) {
  const query = new URLSearchParams({ api_key: key })
  if (channel) query.set('stream', channel)
  if (channel && topic.trim()) query.set('topic', topic.trim())
  return `${origin}/api/v1/external/${tool}?${query}`
}
