// Adapted from Zulip: web/src/message_list_view.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: only the rules for what stands above a message, and the
// name comes again every ten minutes.

import { type Message } from './message'
import { viewOf } from './addresses'

export interface Row {
  message: Message
  /** Another day than the message above. */
  day: boolean
  /** Another topic or conversation than the message above. */
  place: boolean
  /** The first message that wasn't read. */
  line: boolean
  /** Shows who wrote it. */
  sender: boolean
}

/** By the clock, so that it's the same wherever the list begins. */
const part = (m: Message) => Math.floor(m.timestamp / 600)
const dayOf = (m: Message) => new Date(m.timestamp * 1000).toDateString()
const placeOf = (m: Message, me: number) => {
  const view = viewOf(m, me)
  return view.kind === 'direct' ? view.people.join() : `${view.channel} ${view.topic!.toLowerCase()}`
}

export function rowsOf(messages: Message[], me: number, firstUnread?: number): Row[] {
  return messages.map((message, i) => {
    const above = messages[i - 1]
    const day = !above || dayOf(above) !== dayOf(message)
    const place = !above || placeOf(above, me) !== placeOf(message, me)
    const line = message.id === firstUnread
    const sender = day || place || line || above!.sender_id !== message.sender_id || part(above!) !== part(message)
    return { message, day, place, line, sender }
  })
}
