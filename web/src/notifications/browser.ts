// Adapted from Zulip: web/src/desktop_notifications.ts, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to a small module, with a sound that is made here,
// and one tab that tells for all.

import { ref } from 'vue'

export type Permission = 'granted' | 'denied' | 'default' | 'none'

/** What this browser allows. `none` means that it can't show any. */
export const permission = ref<Permission>('none')

let checked = false
/** Phones can have the interface without being able to use it from a page. */
let works = true
export function readPermission() {
  if (typeof Notification === 'undefined' || !isSecureContext) works = false
  else if (!checked && Notification.permission !== 'granted') {
    checked = true
    try {
      new Notification('').close() // without permission it never shows
    } catch {
      works = false
    }
  }
  permission.value = works ? Notification.permission : 'none'
}
export async function askPermission() {
  if (works) await Notification.requestPermission()
  readPermission()
}

export function show(title: string, options: NotificationOptions, onClick: () => void) {
  readPermission()
  if (permission.value !== 'granted') return
  try {
    const one = new Notification(title, options)
    one.addEventListener('click', () => {
      one.close()
      focus()
      onClick()
    })
    return one
  } catch {
    works = false
    readPermission()
  }
}

let context: AudioContext | undefined
let played = -Infinity
let ringing = false
/** Two soft tones, at most once in two seconds. Browsers allow it after a first click. */
export async function ring() {
  const now = performance.now()
  if (now - played < 2000 || ringing || typeof AudioContext === 'undefined') return
  ringing = true
  try {
    context ??= new AudioContext()
    // One that isn't allowed yet would play later, all at once.
    if (context.state !== 'running') await Promise.race([context.resume(), new Promise((resolve) => setTimeout(resolve, 500))])
    if (context.state !== 'running') return
    played = performance.now()
    for (const [after, pitch] of [[0, 660], [0.14, 880]] as const) {
      const start = context.currentTime + after
      const tone = context.createOscillator()
      const volume = context.createGain()
      tone.frequency.value = pitch
      volume.gain.setValueAtTime(0, start)
      volume.gain.linearRampToValueAtTime(0.15, start + 0.01)
      volume.gain.exponentialRampToValueAtTime(0.001, start + 0.35)
      tone.connect(volume).connect(context.destination)
      tone.start(start)
      tone.stop(start + 0.4)
    }
  } catch {
    // Without sound.
  } finally {
    ringing = false
  }
}

const wait = (time: number) => new Promise((resolve) => setTimeout(resolve, time))

// Tabs ask each other who is in use. The person looks at that one, so it decides alone.
const tabs = typeof BroadcastChannel === 'undefined' ? undefined : new BroadcastChannel('whisperwell.tabs')
let inUse = -Infinity
tabs?.addEventListener('message', ({ data }) => {
  if (data === 'who' && document.hasFocus()) tabs.postMessage('me')
  if (data === 'me') inUse = performance.now()
})

const toldKey = 'whisperwell.told'
/** Notes that a message was told. It's false if another tab did that before. */
function claim(id: number) {
  try {
    const told = JSON.parse(localStorage.getItem(toldKey) ?? '[]') as number[]
    if (told.includes(id)) return false
    localStorage.setItem(toldKey, JSON.stringify([...told, id].slice(-200)))
  } catch {
    // Without storage, each tab tells.
  }
  return true
}

/** Whether this tab is the one that tells about a message. */
export async function chosen(id: number) {
  if (!document.hasFocus()) {
    const asked = performance.now()
    tabs?.postMessage('who')
    await wait(300)
    if (inUse >= asked && !document.hasFocus()) return false
  }
  // The lock keeps two tabs from reading the list at the same time.
  if (!navigator.locks) return claim(id)
  try {
    return await navigator.locks.request(toldKey, () => claim(id))
  } catch {
    return claim(id)
  }
}
