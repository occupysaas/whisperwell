// Adapted from Zulip: web/src/message_notifications.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: one function for the screen and the sound, and text of our own.

import { policies, type Channel, type Policy } from '../live/live'
import { isRead, type Message } from '../messages/message'
import { emojiAt } from '../writing/emoji'

export type Way = 'screen' | 'sound'

/** The names of the settings, for each way of telling. */
export const settingNames = {
  screen: { direct: 'enable_desktop_notifications', followed: 'enable_followed_topic_desktop_notifications', all: 'enable_stream_desktop_notifications' },
  email: { direct: 'enable_offline_email_notifications', followed: 'enable_followed_topic_email_notifications', all: 'enable_stream_email_notifications' }, // the server decides
  sound: { direct: 'enable_sounds', followed: 'enable_followed_topic_audible_notifications', all: 'enable_stream_audible_notifications' },
} as const

export interface About { me: number; settings: Record<string, unknown>; channel?: Channel; policy: Policy }

/** Whether someone wants to be told about a message in this way. */
export function wants(way: Way, message: Message, { me, settings, channel, policy }: About) {
  if (message.sender_id === me || isRead(message)) return false
  if (way === 'sound' && settings.notification_sound === 'none') return false
  const names = settingNames[way]
  const on = (name: string) => settings[name] === true
  if (message.type === 'private') return on(names.direct)
  // Mentions, alert words and followed topics count even if the channel is muted.
  if (message.flags.some((flag) => flag === 'mentioned' || flag === 'has_alert_word') && on(names.direct)) return true
  const followed = policy === policies.followed
  if (followed && on(names.followed)) return true
  const all = message.flags.some((flag) => flag.endsWith('wildcard_mentioned')) && on(names.direct)
  if (all && followed && on('enable_followed_topic_wildcard_mentions_notify')) return true
  if (policy === policies.muted) return false
  const quiet = !!channel?.muted && policy === policies.usual
  if (all && (channel?.wildcards ?? (!quiet && on('wildcard_mentions_notify')))) return true
  return !quiet && (channel?.[way] ?? on(names.all))
}

/** A message in one line, without what a spoiler hides. */
/** The same for a whole message. A poll begins with its question. */
export const messageText = (m: Pick<Message, 'content' | 'submessages'>, file: string) => (m.submessages?.length ? textOf(m.content.replace('/poll', ''), file) : textOf(m.content, file))

export function textOf(html: string, file: string) {
  const body = new DOMParser().parseFromString(html, 'text/html').body
  for (const hidden of body.querySelectorAll('.spoiler-content')) hidden.textContent = '…'
  for (const math of body.querySelectorAll('math')) math.replaceWith(math.querySelector('annotation')?.textContent ?? '')
  for (const emoji of body.querySelectorAll('.emoji')) {
    const code = [...emoji.classList].find((name) => name.startsWith('emoji-'))
    emoji.replaceWith(code ? emojiAt(code.slice(6)) : emoji.getAttribute('alt') ?? emoji.textContent)
  }
  for (const block of body.querySelectorAll('p, div, li, br, tr, td, th, pre')) block.before(' ')
  // What someone answers to isn't new.
  const quotes = [...body.querySelectorAll('blockquote')]
  const without = body.cloneNode(true) as HTMLElement
  for (const quote of without.querySelectorAll('blockquote')) quote.remove()
  const plain = (from: HTMLElement) => from.textContent.replace(/\s+/g, ' ').trim()
  const text = (quotes.length && plain(without)) || plain(body) || file
  const letters = [...text]
  return letters.length > 200 ? letters.slice(0, 199).join('').trimEnd() + '…' : text
}
