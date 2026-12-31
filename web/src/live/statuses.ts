/** Which emoji, as in a reaction. */
export interface StatusEmoji { emoji_name: string; emoji_code: string; reaction_type: 'unicode_emoji' | 'realm_emoji' | 'zulip_extra_emoji' }
/** What someone says that they are doing: a text, an emoji, or both. */
export interface Status { text: string; emoji?: StatusEmoji }
/** As the server says it. An event has only what changed. */
export type RawStatus = Partial<StatusEmoji> & { status_text?: string }

/** The status after a change, or nothing if there is none any more. */
export function statusAfter(before: Status | undefined, change: RawStatus): Status | undefined {
  const text = change.status_text ?? before?.text ?? ''
  const emoji = change.emoji_name === undefined ? before?.emoji
    : change.emoji_name ? { emoji_name: change.emoji_name, emoji_code: change.emoji_code ?? '', reaction_type: change.reaction_type ?? 'unicode_emoji' } : undefined
  return text || emoji ? { text, ...emoji && { emoji } } : undefined
}
