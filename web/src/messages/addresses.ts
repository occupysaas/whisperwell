// Adapted from Zulip: web/src/internal_url.ts and web/src/hash_util.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: addresses of our own, and Zulip's are only read.

import type { LocationQuery } from 'vue-router'
import type { Message } from './message'

/** What a list of messages is about. Without a topic, all topics of the channel. */
export type View = { kind: 'channel'; channel: number; topic?: string } | { kind: 'direct'; people: number[] }

const number = (text: unknown) => {
  const digits = typeof text === 'string' ? /^\d{1,15}(?=-|$)/.exec(text)?.[0] : undefined
  return digits ? Number(digits) : undefined
}
const people = (text: string) => {
  const ids = text.replace(/(\d)-.*/, '$1').split(',').map(number)
  return ids.includes(undefined) ? undefined : [...new Set(ids as number[])].sort((a, b) => a - b)
}

/** The address of a view, and of a message in it. A channel's name is only for people. */
export function addressOf(view: View, { near, name }: { near?: number; name?: string } = {}) {
  const slug = name && encodeURIComponent(name.trim().replace(/[\s/\\]+/g, '-'))
  const path = view.kind === 'direct' ? `/direct/${view.people.join(',')}` : `/channel/${view.channel}${slug ? `-${slug}` : ''}`
  const query = new URLSearchParams()
  if (view.kind === 'channel' && view.topic !== undefined) query.set('topic', view.topic)
  if (near !== undefined) query.set('near', String(near))
  return query.size ? `${path}?${query}` : path
}

/** The view at an address, by the router's parts of it. */
export function viewAt(params: Record<string, string | string[] | undefined>, query: LocationQuery): { view: View; near?: number } | undefined {
  const near = number(query.near)
  if (typeof params.people === 'string') {
    const ids = people(params.people)
    return ids && { view: { kind: 'direct', people: ids }, near }
  }
  const channel = number(params.channel)
  if (channel === undefined) return
  const topic = Array.isArray(query.topic) ? query.topic[0] : query.topic
  return { view: { kind: 'channel', channel, ...(topic !== undefined && { topic: topic ?? '' }) }, near }
}

/** Our address for one of Zulip's, such as #narrow/channel/12-lobby/topic/Plan. */
export function fromZulip(hash: string): string | undefined {
  const [start, ...parts] = hash.replace(/^#/, '').split('/')
  if (start !== 'narrow') return
  let view: View | undefined
  let near: number | undefined
  for (let i = 0; i < parts.length && parts[i]; i += 2) {
    const operator = parts[i]!
    let operand
    try {
      operand = decodeURIComponent((parts[i + 1] ?? '').replaceAll('.', '%'))
    } catch {
      return
    }
    if (operator === 'channel' || operator === 'stream') {
      const channel = number(operand)
      if (view || channel === undefined) return
      view = { kind: 'channel', channel }
    } else if (operator === 'topic' || operator === 'subject') {
      if (view?.kind !== 'channel') return
      view.topic = operand
    } else if (operator === 'dm' || operator === 'pm-with') {
      const ids = people(operand)
      if (view || !ids) return
      view = { kind: 'direct', people: ids }
    } else if (operator === 'near') {
      near = number(operand)
      if (near === undefined) return
    } else if (operator !== 'with') return // `with` follows moved topics: M6
  }
  return view && addressOf(view, { near })
}

/** Text in Zulip's addresses. */
export const inHash = (text: string) => encodeURIComponent(text).replace(/[.!'()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`).replaceAll('%', '.')

/** Zulip's address of a message, which programs written for Zulip open too. */
export const hashOf = (view: View, near: number, name = '') => view.kind === 'direct'
  ? `#narrow/dm/${view.people.join(',')}${view.people.length > 1 ? '-group' : '-dm'}/near/${near}`
  : `#narrow/channel/${view.channel}-${inHash(name.replaceAll(' ', '-'))}/topic/${inHash(view.topic ?? '')}/near/${near}`

/** Who else is in a conversation. Alone, it's the person themself. */
export function others(ids: number[], me: number) {
  const rest = ids.filter((id) => id !== me).sort((a, b) => a - b)
  return rest.length ? rest : [me]
}

const lower = (topic: string) => topic.toLowerCase()

/** The view of a message's topic or conversation. */
export const viewOf = (m: Message, me: number): View => typeof m.display_recipient === 'string'
  ? { kind: 'channel', channel: m.stream_id!, topic: m.subject }
  : { kind: 'direct', people: others(m.display_recipient.map((p) => p.id), me) }

/** Whether a message is in a view. Topics are the same whatever their capitals. */
export function belongs(m: Message, view: View, me: number) {
  const its = viewOf(m, me)
  if (its.kind === 'direct') return view.kind === 'direct' && its.people.join() === others(view.people, me).join()
  return view.kind === 'channel' && its.channel === view.channel && (view.topic === undefined || lower(its.topic!) === lower(view.topic))
}

/** The filters that ask the server for a view. */
export const narrowOf = (view: View, me: number) => view.kind === 'direct'
  ? [{ operator: 'dm', operand: others(view.people, me) }]
  : [{ operator: 'channel', operand: view.channel }, ...(view.topic === undefined ? [] : [{ operator: 'topic', operand: view.topic }])]
