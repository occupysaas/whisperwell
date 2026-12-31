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
/** Two soft tones, at most once in two seconds. Browsers allow it after a first click. */
export async function ring() {
  const now = performance.now()
  if (now - played < 2000 || typeof AudioContext === 'undefined') return
  played = now
  try {
    context ??= new AudioContext()
    // One that isn't allowed yet would play later, all at once.
    if (context.state !== 'running') await Promise.race([context.resume(), new Promise((resolve) => setTimeout(resolve, 500))])
    if (context.state !== 'running') return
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
  }
}

const wait = (time: number) => new Promise((resolve) => setTimeout(resolve, time))

/** Whether this tab is the one that tells about a message. The one in use goes first. */
export async function chosen(id: number) {
  if (!document.hasFocus()) await wait(300)
  if (!navigator.locks) return true
  return new Promise<boolean>((resolve) => {
    navigator.locks.request(`whisperwell-told-${id}`, { ifAvailable: true }, async (lock) => {
      resolve(!!lock)
      if (lock) await wait(10_000) // longer than another tab can be late
    }).catch(() => resolve(true))
  })
}
