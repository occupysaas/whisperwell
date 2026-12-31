import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h } from 'vue'
import { useCollected } from './announce'
import { actionOf, press, shortcuts, useShortcuts } from './shortcuts'

afterEach(() => {
  document.body.innerHTML = ''
  vi.useRealTimers()
})

/** The event as the page gets it, from an element. */
function type(key: string, more: KeyboardEventInit = {}, html = '<main><p></p></main>', from = 'p') {
  document.body.innerHTML = html
  let got: KeyboardEvent | undefined
  const listen = (event: KeyboardEvent) => (got = event)
  addEventListener('keydown', listen, { once: true })
  document.querySelector(from)!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more }))
  return got!
}

it.each([
  ['j', {}, 'next'], ['ArrowDown', {}, 'next'], ['J', {}, 'next'], ['M', { shiftKey: true }, 'mute'], ['m', {}, 'move'],
  ['?', { shiftKey: true }, 'help'], ['>', { shiftKey: true }, 'quote'], ['Enter', {}, 'write'], ['Enter', { shiftKey: true }, undefined],
  ['о', { code: 'KeyJ' }, 'next'], ['Ш', { code: 'KeyI', shiftKey: true }, 'inbox'], ['é', { code: 'Digit2' }, undefined],
  ['j', { ctrlKey: true }, undefined], ['s', { metaKey: true }, undefined], ['j', { altKey: true }, undefined],
  ['j', { repeat: true }, 'next'], ['c', { repeat: true }, undefined], ['k', { ctrlKey: true }, undefined], ['Escape', {}, undefined],
])('%s %o means %s', (key, more, want) => {
  expect(actionOf(type(key, more))).toBe(want)
})

it.each([
  ['j', '<main><input></main>', 'input'], ['j', '<div contenteditable><b></b></div>', 'b'], ['j', '<div role="menu"><button></button></div>', 'button'],
  ['j', '<main><p></p></main><dialog open></dialog>', 'p'], ['Enter', '<main><a href="/"><b></b></a></main>', 'b'], ['ArrowDown', '<nav><a href="/"></a></nav>', 'a'],
])('leaves %s alone in %s', (key, html, from) => {
  expect(actionOf(type(key, {}, html, from))).toBeUndefined()
})
it('still takes letters on a button', () => {
  expect(actionOf(type('j', {}, '<main><button></button></main>', 'button'))).toBe('next')
})

it('asks the newest view first, and stops when it is gone', () => {
  const done: string[] = []
  const view = (name: string, answer?: boolean) => {
    const app = createApp(defineComponent({ setup() {
    useShortcuts({ next: () => { done.push(name); return answer } })
    return () => h('i')
  } }))
    app.mount(document.createElement('div'))
    return app
  }
  view('page')
  const top = view('list', false)
  const event = type('j')
  expect(press(event)).toBe(true)
  expect(event.defaultPrevented).toBe(true)
  expect(done).toEqual(['list', 'page'])
  top.unmount()
  press(type('j'))
  expect(done).toEqual(['list', 'page', 'page'])
  expect(press(type('e'))).toBe(false)
})

it('has each key once', () => {
  const keys = Object.values(shortcuts).flat().flatMap((one) => [...one.keys] as string[])
  expect(new Set(keys).size).toBe(keys.length)
})

it('tells the first at once and the others together', () => {
  vi.useFakeTimers()
  const told: number[][] = []
  const { add, stop } = useCollected<number>((all) => told.push(all), 10_000)
  add(1)
  expect(told).toEqual([[1]])
  add(2)
  add(3)
  vi.advanceTimersByTime(9_999)
  expect(told).toHaveLength(1)
  vi.advanceTimersByTime(1)
  expect(told[1]).toEqual([2, 3])
  add(4)
  expect(told).toHaveLength(2)
  vi.advanceTimersByTime(10_000)
  expect(told[2]).toEqual([4])
  vi.advanceTimersByTime(10_000)
  add(5)
  expect(told[3]).toEqual([5])
  add(6)
  stop()
  vi.advanceTimersByTime(60_000)
  expect(told).toHaveLength(4)
})
