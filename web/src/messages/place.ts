import { nextTick, onBeforeUnmount, onMounted, type Ref, type ShallowRef } from 'vue'

/** Room for the bar that stays at the top, and a little of what was read before. */
const above = 72

export interface Seen { first: number; last: number }

/**
 * Keeps the reader's place in a list that changes above, below and in itself. Each
 * message is an element with data-message in `list`, which scrolls in `box`.
 */
export function usePlace(box: Readonly<ShallowRef<HTMLElement | null>>, list: Readonly<ShallowRef<HTMLElement | null>>, options: {
  /** Whether nothing is newer than the end of the list. */
  newest: Ref<boolean>
  /** The first message that isn't read. Following new ones stops there. */
  firstUnread: () => number | undefined
  /** What is on the screen now. `passed` is false after a jump. */
  moved: (seen: Seen | undefined, passed: boolean) => void
}) {
  let kept: { id: number; offset: number } | undefined
  let atEnd = false
  let height = 0
  let top = 0

  const elements = () => [...(list.value?.querySelectorAll<HTMLElement>('[data-message]') ?? [])]
  const idOf = (e: HTMLElement) => Number(e.dataset.message)
  const gap = () => box.value!.scrollHeight - box.value!.scrollTop - box.value!.clientHeight

  /** The first element whose bottom is below y, by halving. */
  function firstBelow(all: HTMLElement[], y: number) {
    let from = 0
    let to = all.length
    while (from < to) {
      const middle = (from + to) >> 1
      if (all[middle]!.getBoundingClientRect().bottom > y) to = middle
      else from = middle + 1
    }
    return from
  }

  /** Notes the place, and says what is on the screen. */
  function note(passed: boolean) {
    if (!box.value) return
    const frame = box.value.getBoundingClientRect()
    const all = elements()
    const first = firstBelow(all, frame.top + 1)
    // A message was seen when its end was.
    const last = firstBelow(all, frame.bottom + 1) - 1
    // Hold the first message that begins on the screen: what is above it can grow. The
    // first one of the list changes when others come above it, such as its name.
    let held = all[first]
    const next = all[first + 1]
    if (held && next && (first === 0 || held.getBoundingClientRect().top < frame.top) && next.getBoundingClientRect().top < frame.bottom) held = next
    kept = held && { id: idOf(held), offset: held.getBoundingClientRect().top - frame.top }
    atEnd = options.newest.value && gap() < 8
    height = box.value.scrollHeight
    top = box.value.scrollTop
    options.moved(all[first] && { first: idOf(all[first]), last: last < 0 ? 0 : idOf(all[last]!) }, passed)
  }

  /** Puts the place back after something changed, or follows the end. */
  function settle() {
    if (!box.value || !kept) return
    const all = elements()
    const element = all.find((e) => idOf(e) >= kept!.id) ?? all.at(-1)
    const start = box.value.getBoundingClientRect().top
    if (element) {
      const move = element.getBoundingClientRect().top - start - (idOf(element) === kept.id ? kept.offset : 0)
      if (Math.abs(move) >= 0.5) box.value.scrollTop += move
    }
    if (atEnd && options.newest.value) {
      const unread = options.firstUnread()
      const stop = unread === undefined ? undefined : all.find((e) => idOf(e) >= unread)
      const room = stop ? stop.getBoundingClientRect().top - start - above : Infinity
      const move = Math.min(gap(), room)
      if (move > 0) box.value.scrollTop += move
    }
    note(true)
  }

  function onScroll() {
    if (!box.value || box.value.scrollTop === top) return
    // Something grew in the same moment. The end is still where someone wants to be.
    if (atEnd && box.value.scrollHeight !== height && box.value.scrollTop >= top) return settle()
    note(true)
  }

  /** Goes to a message, with some of what is before it, or to the end. */
  async function go(id?: number) {
    await nextTick()
    if (!box.value) return
    const element = id === undefined ? undefined : elements().find((e) => idOf(e) >= id)
    if (element) box.value.scrollTop += element.getBoundingClientRect().top - box.value.getBoundingClientRect().top - Math.max(above, box.value.clientHeight / 4)
    else box.value.scrollTop = box.value.scrollHeight
    note(false)
  }

  // It runs after the layout and before the browser paints.
  const watcher = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(settle)
  onMounted(() => {
    if (box.value) watcher?.observe(box.value)
    if (list.value) watcher?.observe(list.value)
  })
  onBeforeUnmount(() => watcher?.disconnect())

  return { settle, onScroll, go, note, place: () => kept?.id, forget: () => (kept = undefined) }
}
