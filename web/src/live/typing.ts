// Adapted from Zulip: web/src/typing_data.ts and web/shared/src/typing_status.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: one list for all places, and a small timer for what this person writes.

import { ref } from 'vue'

/** Milliseconds: after the last start, between two starts, and without a key. */
export interface Times { expires: number; repeats: number; stops: number }
export const usualTimes: Times = { expires: 45_000, repeats: 30_000, stops: 12_000 }

/** Who is writing where. Without news for a while, they stopped. */
export function useTypists(times: () => Times) {
  const places = ref(new Map<string, number[]>())
  const timers = new Map<string, number>()
  function stop(place: string, person: number) {
    const key = `${person} ${place}`
    window.clearTimeout(timers.get(key))
    timers.delete(key)
    const left = places.value.get(place)?.filter((id) => id !== person)
    if (left?.length) places.value.set(place, left)
    else places.value.delete(place)
  }
  function start(place: string, person: number) {
    const key = `${person} ${place}`
    window.clearTimeout(timers.get(key))
    timers.set(key, window.setTimeout(() => stop(place, person), times().expires))
    const there = places.value.get(place) ?? []
    if (!there.includes(person)) places.value.set(place, [...there, person])
  }
  function clear() {
    for (const timer of timers.values()) window.clearTimeout(timer)
    timers.clear()
    places.value = new Map()
  }
  /** Those at a place. A whole channel has those in all its topics. */
  const at = (place: string) => [...new Set([...places.value].filter(([p]) => p === place || (/^c\d+$/.test(place) && p.startsWith(`${place} `))).flatMap(([, ids]) => ids))]
  return { start, stop, clear, at }
}

/** Says when this person begins and stops to write somewhere. `where` is what `tell` gets. */
export function tellTyping<T>(times: () => Times, send: (op: 'start' | 'stop', where: T) => Promise<unknown>) {
  let now: { place: string; where: T; told: number } | undefined
  let timer: number | undefined
  let waiting = 0
  let last: Promise<unknown> = Promise.resolve()
  /** One after another, so that a start never comes after its stop. */
  function tell(op: 'start' | 'stop', where: T, mine = now) {
    const go = () => send(op, where).catch(() => {
      if (mine) mine.told = -Infinity // the next key tries again
    })
    last = (waiting++ ? last.then(go) : go()).finally(() => waiting--)
  }
  function stop() {
    window.clearTimeout(timer)
    if (now) tell('stop', now.where)
    now = undefined
  }
  function key(place: string, where: T) {
    if (now?.place !== place) stop()
    if (!now || Date.now() - now.told >= times().repeats) {
      now = { place, where, told: Date.now() }
      tell('start', where)
    }
    window.clearTimeout(timer)
    timer = window.setTimeout(stop, times().stops)
  }
  return { key, stop }
}
