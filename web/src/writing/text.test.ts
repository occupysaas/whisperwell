import { expect, it } from 'vitest'
import { readDrafts, saveDraft } from './drafts'
import { code, fenceFor, inFence, lines, link, wrap, type Edit } from './edit'
import { findEmoji } from './emoji'
import { personText, placeText, tokenAt } from './suggest'

/** The text after a change, with what is selected in [ ]. */
const after = (text: string, e: Edit) => {
  const all = text.slice(0, e.from) + e.text + text.slice(e.to)
  return `${all.slice(0, e.start)}[${all.slice(e.start, e.end)}]${all.slice(e.end)}`
}
it('wraps and unwraps', () => {
  expect(after('a word', wrap('a word', 2, 6, '**'))).toBe('a **[word]**')
  expect(after('a **word**', wrap('a **word**', 4, 8, '**'))).toBe('a [word]')
  expect(after('**word**', wrap('**word**', 0, 8, '**'))).toBe('[word]')
  // Bold isn't italic twice.
  expect(after('**word**', wrap('**word**', 2, 6, '*'))).toBe('***[word]***')
  expect(after('***word***', wrap('***word***', 3, 7, '*'))).toBe('**[word]**')
  expect(after('two words ', wrap('two words ', 4, 10, '*'))).toBe('two *[words]* ')
  expect(after('', wrap('', 0, 0, '**'))).toBe('**[]**')
})
it('marks lines, code and links', () => {
  expect(after('a\nb\nc', lines('a\nb\nc', 0, 3, '- '))).toBe('[- a\n- b]\nc')
  expect(after('- a\n- b', lines('- a\n- b', 0, 7, '- '))).toBe('[a\nb]')
  expect(after('x', code('x', 0, 1))).toBe('`[x]`')
  expect(after('x\n```y', code('x\n```y', 0, 6))).toBe('````\n[x\n```y]\n````')
  expect(after('here', link('here', 0, 4))).toBe('[here]([https://])')
  expect(after('https://a.b', link('https://a.b', 0, 11))).toBe('[[]](https://a.b)')
  expect(fenceFor('no')).toBe('```')
  expect(fenceFor('a\n\u0002`\u0003``')).toBe('````')
})
it('knows an open block of code', () => {
  expect(inFence('```\nx', 5)).toBe(true)
  expect(inFence('```\nx\n```\n', 10)).toBe(false)
  expect(inFence('````\n```\n', 9)).toBe(true)
})
it('finds what someone is typing', () => {
  const at = (text: string) => tokenAt(text, text.length)
  expect(at('hi @mei')).toEqual({ kind: 'mention', from: 3, silent: false, query: 'mei' })
  expect(at('@_**Mei L')).toMatchObject({ kind: 'mention', silent: true, query: 'Mei L' })
  expect(at('see #lob')).toEqual({ kind: 'channel', from: 4, query: 'lob' })
  expect(at('#**lobby** >pl')).toEqual({ kind: 'topic', from: 0, channel: 'lobby', query: 'pl' })
  expect(at('#lobby>pl')).toMatchObject({ kind: 'topic', channel: 'lobby', query: 'pl' })
  expect(at(':ta')).toEqual({ kind: 'emoji', from: 0, query: 'ta' })
  expect(at('/Dep')).toEqual({ kind: 'command', from: 0, query: 'Dep' })
  expect(tokenAt('/dep now', 4)).toMatchObject({ kind: 'command', query: 'dep' })
  expect(tokenAt('/deployment', 4)).toBeUndefined()
  for (const none of ['mei@example.com', 'a:b', '10:30', ':t', '@ mei', '# title', '```\n@mei', '@**Mei** ', 'a /dep', '\n/dep', '/dep x', '/a/b']) expect(at(none), none).toBeUndefined()
})
it('writes names that the server understands', () => {
  expect(personText('Mei', 5, true)).toBe('@**Mei**')
  expect(personText('Mei', 5, false, true)).toBe('@_**Mei|5**')
  expect(personText('all', 5, true)).toBe('@**|5**')
  expect(placeText(3, 'lobby', 'Plan')).toBe('#**lobby>Plan**')
  expect(placeText(3, 'a*b', 'c.d')).toBe('[#a&#42;b > c.d](#narrow/channel/3-a.2Ab/topic/c.2Ed)')
})
it('finds emoji by any of their names', () => {
  const list = [{ name: '+1', code: '1f44d', others: ['thumbs_up'], character: '👍' }, { name: 'tada', code: '1f389', others: ['party'], character: '🎉' }]
  expect(findEmoji(list, 'thumbs up').map((e) => e.name)).toEqual(['+1'])
  expect(findEmoji(list, '').map((e) => e.name)).toEqual(['+1', 'tada'])
})
it('keeps a hundred drafts for a month', () => {
  localStorage.clear()
  const now = Date.now()
  for (let i = 0; i < 101; i++) saveDraft(9, `d${i}`, { text: 'x', at: now - i })
  expect(Object.keys(readDrafts(9))).toHaveLength(100)
  saveDraft(9, 'd0', { text: 'older', at: now - 5 })
  expect(readDrafts(9).d0!.text).toBe('x')
  saveDraft(9, 'd0', { text: '', topic: 'Plan', at: now + 1 })
  expect(readDrafts(9).d0!.topic).toBe('Plan')
  expect(readDrafts(9, now + 31 * 24 * 3600 * 1000)).toEqual({})
})
