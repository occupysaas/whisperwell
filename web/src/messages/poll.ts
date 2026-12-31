// Adapted from Zulip: web/src/poll_data.ts, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: one function that
// reads all changes at once and passes over what it doesn't know.
import type { Message } from './message'

export interface Poll {
  question: string
  /** In the order they were added. Voters are in the order of their votes. */
  options: { key: string; text: string; voters: number[] }[]
}
const most = 1000

function read(content: string): Record<string, unknown> | undefined {
  try {
    const data: unknown = JSON.parse(content)
    return typeof data === 'object' && data !== null && !Array.isArray(data) ? (data as Record<string, unknown>) : undefined
  } catch {
    return undefined
  }
}

/** The poll in a message as it stands now, if it has one. */
export function pollOf(message: Pick<Message, 'sender_id' | 'submessages'>): Poll | undefined {
  const [first, ...changes] = message.submessages ?? []
  const start = first && read(first.content)
  if (start?.widget_type !== 'poll') return undefined
  const data = (start.extra_data ?? {}) as { question?: unknown; options?: unknown }
  const options = new Map<string, Poll['options'][number]>()
  function add(from: string, number: unknown, text: unknown) {
    if (typeof text !== 'string' || typeof number !== 'number' || number < 0 || number > most) return
    if ([...options.values()].some((o) => o.text === text)) return
    options.set(`${from},${number}`, { key: `${from},${number}`, text, voters: [] })
  }
  let question = typeof data.question === 'string' ? data.question : ''
  if (Array.isArray(data.options)) data.options.forEach((text, i) => add('canned', i, text))
  for (const { sender_id: who, content } of changes) {
    const change = read(content)
    if (change?.type === 'new_option') add(String(who), change.idx, change.option)
    else if (change?.type === 'question' && who === message.sender_id && typeof change.question === 'string') question = change.question
    else if (change?.type === 'vote') {
      const option = options.get(String(change.key))
      if (!option) continue
      const others = option.voters.filter((id) => id !== who)
      option.voters = change.vote === 1 ? [...others, who] : others
    }
  }
  return { question, options: [...options.values()] }
}

/** The number for the next option that someone adds. */
export function nextNumber(message: Pick<Message, 'submessages'>, me: number) {
  const mine = (message.submessages ?? []).filter((s) => s.sender_id === me).map((s) => read(s.content)).filter((c) => c?.type === 'new_option')
  return Math.max(0, ...mine.map((c) => Number(c!.idx))) + 1
}

/** What to send for a new poll. */
export const pollText = (question: string, options: string) => [`/poll ${question.trim()}`, ...options.split('\n').map((o) => o.trim()).filter(Boolean).map((o) => `- ${o}`)].join('\n')
