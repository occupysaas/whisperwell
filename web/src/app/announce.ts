import { nextTick, ref } from 'vue'

/** What screen readers say next, once they have finished. App.vue has the place for it. */
export const announcement = ref('')

export async function announce(text: string) {
  announcement.value = '' // the same words again are news too
  await nextTick()
  announcement.value = text
}

/** Tells the first at once, and those of the next seconds together. */
export function useCollected<T>(tell: (all: T[]) => void, wait = 10_000) {
  let waiting: T[] = []
  let timer: ReturnType<typeof setTimeout> | undefined
  function pause() {
    timer = setTimeout(() => {
      timer = undefined
      if (!waiting.length) return
      const all = waiting
      waiting = []
      tell(all)
      pause()
    }, wait)
  }
  function add(one: T) {
    if (timer) return void waiting.push(one)
    tell([one])
    pause()
  }
  function stop() {
    clearTimeout(timer)
    timer = undefined
    waiting = []
  }
  return { add, stop }
}
