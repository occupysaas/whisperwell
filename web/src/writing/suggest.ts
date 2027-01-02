// Adapted from Zulip: web/src/composebox_typeahead.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: only people, groups, channels, topics, emoji and commands, with fewer
// rules for where they begin.

import { inHash } from '../messages/addresses'
import { inFence } from './edit'

export type Token = { from: number; query: string } & ({ kind: 'mention'; silent: boolean } | { kind: 'channel' } | { kind: 'emoji' } | { kind: 'command' } | { kind: 'topic'; channel: string })

const begins = String.raw`(?:^|[\s([{"'“‘/])`
const mention = new RegExp(`${begins}(@(_?)(?:\\*{0,2})([^@*\\n]{0,40}))$`)
const topic = new RegExp(`${begins}(#\\*\\*([^*>\\n]+)(?:\\*\\* ?)?>([^*\\n]{0,60}))$`)
const bareTopic = new RegExp(`${begins}(#([^*>\\s][^*>\\n]*)>([^*\\n]{0,60}))$`)
const channel = new RegExp(`${begins}(#(?:\\*{0,2})([^#*>\\s][^#*>\\n]{0,59}|))$`)
const emoji = new RegExp(`${begins}(:([\\w+-]{2,40}))$`)

/** What someone is typing at this place, if it is something to choose. */
export function tokenAt(text: string, at: number): Token | undefined {
  // Not inside of a word that goes on.
  const command = /^(?:\s|$)/.test(text.slice(at)) && /^\/([a-z0-9_-]{0,32})$/i.exec(text.slice(0, at))
  if (command) return { kind: 'command', from: 0, query: command[1]! }
  const line = text.slice(Math.max(text.lastIndexOf('\n', at - 1) + 1, at - 200), at)
  const found = (m: RegExpExecArray | null) => m && at - m[1]!.length
  let m = mention.exec(line)
  let token: Token | undefined
  if (m) token = { kind: 'mention', from: found(m)!, silent: !!m[2], query: m[3]! }
  else if ((m = topic.exec(line) ?? bareTopic.exec(line))) token = { kind: 'topic', from: found(m)!, channel: m[2]!, query: m[3]! }
  else if ((m = channel.exec(line))) token = { kind: 'channel', from: found(m)!, query: m[2]! }
  else if ((m = emoji.exec(line))) token = { kind: 'emoji', from: found(m)!, query: m[2]! }
  // A space at the start is a sentence and not a name. In code nothing is one.
  return token && !token.query.startsWith(' ') && !inFence(text, at) ? token : undefined
}

const special = new Set(['all', 'everyone', 'channel', 'stream', 'topic'])
/** Mentions a person. The number is needed if the name isn't enough, or has signs with a meaning. */
export function personText(name: string, id: number, unique: boolean, silent = false) {
  const start = silent ? '@_**' : '@**'
  if (/[*|\n]/.test(name) || special.has(name)) return `${start}|${id}**`
  return unique ? `${start}${name}**` : `${start}${name}|${id}**`
}

/** As the server writes these signs in the text of a link. */
const signs: Record<string, string> = { '&': '&amp;', '>': '&gt;', '*': '&#42;', '`': '&#96;', '[': '&#91;', ']': '&#93;', $$: '&#36;&#36;' }
/** Links to a channel or topic, also if its name has signs with a meaning. */
export function placeText(id: number, name: string, topicName?: string) {
  if (!/[*>&[\]\n`]|\$\$/.test(name) && !(topicName !== undefined && /[*>&[\]\n`]|\$\$/.test(topicName)) && topicName !== '') return `#**${name}${topicName === undefined ? '' : `>${topicName}`}**`
  const label = (text: string) => text.replace(/[&>*`[\]]|\$\$/g, (sign) => signs[sign]!)
  return `[#${label(name)}${topicName === undefined ? '' : ` > ${label(topicName || 'general chat')}`}](#narrow/channel/${id}-${inHash(name.replaceAll(' ', '-'))}${topicName === undefined ? '' : `/topic/${inHash(topicName)}`})`
}
