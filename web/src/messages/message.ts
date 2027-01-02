import type { Part } from './parts'

export interface Reaction { user_id: number; emoji_name: string; emoji_code: string; reaction_type: string }

/** A poll that starts in a message, or a change to it. The content is JSON. */
export interface Submessage { id: number; message_id: number; sender_id: number; msg_type: string; content: string }

/** A message as the server sends it, in lists and events. */
export interface Message {
  id: number
  type: string
  sender_id: number
  sender_full_name: string
  /** Only in channels. */
  stream_id?: number
  /** The topic. */
  subject: string
  /** The name of the channel, or everyone in the conversation. */
  display_recipient: string | { id: number; full_name: string }[]
  /** HTML that the server made safe. */
  content: string
  /** Seconds. */
  timestamp: number
  flags: string[]
  /** When its text changed last. */
  last_edit_timestamp?: number
  last_moved_timestamp?: number
  /** In the order they were added. */
  reactions?: Reaction[]
  /** The poll and what people did with it, in order. */
  submessages?: readonly Submessage[]
  /** What a message with buttons shows instead of its content. */
  whisperwell_parts?: readonly Part[]
}

export const sameEmoji = (a: Pick<Reaction, 'emoji_code' | 'reaction_type'>, b: typeof a) => a.emoji_code === b.emoji_code && a.reaction_type === b.reaction_type

/** The reactions of each emoji, by who came first. */
export function byEmoji(reactions: readonly Reaction[]) {
  const all: { first: Reaction; people: number[] }[] = []
  for (const r of reactions) {
    const found = all.find((one) => sameEmoji(one.first, r))
    if (found) found.people.push(r.user_id)
    else all.push({ first: r, people: [r.user_id] })
  }
  return all
}

export const isRead = (m: Message) => m.flags.includes('read')
