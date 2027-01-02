import { expect, test } from 'vitest'
import { windowKey } from './parts'
import { forgetPrograms, forms, hearPrograms, notesIn } from './programs'

test('a form opens only in the window of the click, and a new version replaces it', () => {
  const view = (id: number, title: string) => ({ id, bot: 9, title, parts: [] })
  hearPrograms({ op: 'view', window: 'another', view: view(1, 'x') })
  expect(forms.value).toEqual([])
  hearPrograms({ op: 'view', window: windowKey, view: view(1, 'a') })
  hearPrograms({ op: 'view', window: windowKey, view: view(2, 'b') })
  hearPrograms({ op: 'view', window: windowKey, view: view(1, 'c') })
  expect(forms.value.map((f) => f.title)).toEqual(['c', 'b'])
  forgetPrograms()
  expect(forms.value).toEqual([])
})

test('a message for one person stands where it belongs', () => {
  const note = (id: number, more: object) => hearPrograms({ op: 'note', note: { id, bot: 9, channel: null, people: null, topic: null, html: '' , ...more } })
  note(1, { channel: 5 })
  note(2, { channel: 5, topic: 'Food' })
  note(3, { people: [7, 9] })
  const ids = (view: Parameters<typeof notesIn>[0]) => notesIn(view, 7).map((n) => n.id)
  expect(ids({ kind: 'channel', channel: 5 })).toEqual([1, 2])
  expect(ids({ kind: 'channel', channel: 5, topic: 'food' })).toEqual([2])
  expect(ids({ kind: 'channel', channel: 5, topic: '' })).toEqual([1])
  expect(ids({ kind: 'direct', people: [9] })).toEqual([3])
  expect(ids({ kind: 'direct', people: [8] })).toEqual([])
})
