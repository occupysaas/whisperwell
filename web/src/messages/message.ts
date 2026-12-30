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
}

export const isRead = (m: Message) => m.flags.includes('read')
