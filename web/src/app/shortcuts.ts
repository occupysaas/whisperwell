// Adapted from Zulip: web/src/hotkey.ts, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the main keys only, in one list that the app's help shows too,
// also for keyboards without Latin letters, and they can be turned off.

import { defineStore } from 'pinia'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

/** All keys, as the help shows them. */
export const shortcuts = {
  'keys.reading': [
    { action: 'next', keys: ['J', 'ArrowDown'], label: 'keys.next' },
    { action: 'previous', keys: ['K', 'ArrowUp'], label: 'keys.previous' },
    { action: 'newest', keys: ['G', 'End'], label: 'messages.toNewest' },
    { action: 'write', keys: ['R', 'Enter'], label: 'keys.write' },
    { action: 'leave', keys: ['Escape'], label: 'keys.leave' },
  ],
  'keys.message': [
    { action: 'quote', keys: ['>'], label: 'message.quote' },
    { action: 'react', keys: [':'], label: 'message.react' },
    { action: 'thumb', keys: ['+'], label: 'keys.thumb' },
    { action: 'edit', keys: ['E'], label: 'message.edit' },
    { action: 'move', keys: ['M'], label: 'move.action' },
    { action: 'menu', keys: ['I'], label: 'message.menu' },
    { action: 'place', keys: ['S'], label: 'keys.place' },
  ],
  'keys.around': [
    { action: 'compose', keys: ['C', 'X'], label: 'compose.new' },
    { action: 'unreadTopic', keys: ['N'], label: 'keys.unreadTopic' },
    { action: 'unreadDirect', keys: ['P'], label: 'keys.unreadDirect' },
    { action: 'inbox', keys: ['Shift+I'], label: 'nav.inbox' },
    { action: 'mute', keys: ['Shift+M'], label: 'keys.mute' },
    { action: 'search', keys: ['/'], label: 'search.title' },
    { action: 'switch', keys: ['Control+K'], label: 'switch.title' },
    { action: 'help', keys: ['?'], label: 'keys.help' },
  ],
} as const
type Shortcut = (typeof shortcuts)[keyof typeof shortcuts][number]
export type Action = Exclude<Shortcut['action'], 'leave' | 'switch'>
const all: readonly Shortcut[] = Object.values(shortcuts).flat()

const KEY = 'whisperwell.keys'
export const useShortcutStore = defineStore('shortcuts', () => {
  const on = ref(true)
  try {
    on.value = localStorage.getItem(KEY) !== 'off'
  } catch {
    // storage can be blocked
  }
  watch(on, (value) => {
    try {
      localStorage.setItem(KEY, value ? 'on' : 'off')
    } catch {
      // The choice still holds until the page closes.
    }
  })
  return { on }
})

/** A key as the list writes it. */
export function keyOf(event: KeyboardEvent) {
  let key = event.key
  if ([...key].length === 1 && /\p{L}/u.test(key)) {
    // Without Latin letters, the key in the same place counts.
    if (!/^[a-z]$/i.test(key)) key = /^Key([A-Z])$/.exec(event.code)?.[1] ?? key
    key = (event.shiftKey ? 'Shift+' : '') + key.toUpperCase()
  } else if (event.shiftKey && key.length > 1) key = 'Shift+' + key
  return key
}

const controls = 'a, button, summary, audio, video'
/** What a key means now, or nothing while someone writes or uses a menu. */
export function actionOf(event: KeyboardEvent): Action | undefined {
  if (event.defaultPrevented || event.isComposing) return
  // Some keyboards need AltGr for a sign. A letter with it is something else.
  if ((event.ctrlKey || event.metaKey || event.altKey) && (!event.getModifierState('AltGraph') || /\p{L}/u.test(event.key))) return
  const target = event.target instanceof Element ? event.target : document.body
  if (target.closest('input, textarea, select, [contenteditable], [role=menu], [role=listbox]') || document.querySelector('dialog[open]')) return
  const key = keyOf(event)
  const found = all.find((one) => (one.keys as readonly string[]).includes(key))
  if (!found || found.action === 'leave' || found.action === 'switch') return
  // Holding a key down reads on, and does nothing else again and again.
  if (event.repeat && found.action !== 'next' && found.action !== 'previous') return
  if (key === 'Enter' && target.closest(controls)) return
  // These scroll whatever else has the focus.
  if (/^(Arrow|End)/.test(key) && target !== document.body && !target.closest('main')) return
  return found.action
}

type Handlers = Partial<Record<Action, () => unknown>>
const able: Handlers[] = []
/** Says what a view can do while it's open. A function returns false if it can't now. */
export function useShortcuts(handlers: Handlers) {
  onMounted(() => able.push(handlers))
  onBeforeUnmount(() => able.splice(able.indexOf(handlers), 1))
}
/** Does what a key means, and says whether anything did. */
export function press(event: KeyboardEvent) {
  const action = actionOf(event)
  if (!action) return false
  for (const handlers of able.toReversed()) {
    if (!handlers[action] || handlers[action]() === false) continue
    event.preventDefault()
    return true
  }
  return false
}
