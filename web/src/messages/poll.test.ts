import { expect, it } from 'vitest'
import { nextNumber, pollOf, pollText, withChange } from './poll'

const start = { id: 1, message_id: 5, sender_id: 7, msg_type: 'widget', content: '{"widget_type": "poll", "extra_data": {"question": "Lunch?", "options": ["Soup", "Rice", "Soup"]}}' }
let id = 1
const from = (sender_id: number, change: unknown) => ({ id: ++id, message_id: 5, sender_id, msg_type: 'widget', content: JSON.stringify(change) })

it('counts the votes', () => {
  const poll = pollOf({ sender_id: 7, submessages: [start,
    from(8, { type: 'vote', key: 'canned,0', vote: 1 }), from(9, { type: 'vote', key: 'canned,0', vote: 1 }), from(8, { type: 'vote', key: 'canned,0', vote: -1 }),
    from(8, { type: 'new_option', option: 'Bread', idx: 1 }), from(9, { type: 'new_option', option: 'Bread', idx: 1 }), from(7, { type: 'vote', key: '8,1', vote: 1 }),
    from(7, { type: 'vote', key: '9,1', vote: 1 }), from(8, { type: 'question', question: 'Mine?' }), from(7, { type: 'question', question: 'Lunch today?' })] })
  expect(poll).toEqual({ question: 'Lunch today?', options: [
    { key: 'canned,0', text: 'Soup', voters: [9] }, { key: 'canned,1', text: 'Rice', voters: [] }, { key: '8,1', text: 'Bread', voters: [7] }] })
})

it('passes over what it does not know', () => {
  expect(pollOf({ sender_id: 7 })).toBeUndefined()
  expect(pollOf({ sender_id: 7, submessages: [] })).toBeUndefined()
  expect(pollOf({ sender_id: 7, submessages: [{ ...start, content: '{"widget_type": "todo"}' }] })).toBeUndefined()
  expect(pollOf({ sender_id: 7, submessages: [{ ...start, content: '{' }] })).toBeUndefined()
  expect(pollOf({ sender_id: 7, submessages: [{ ...start, content: '{"widget_type": "poll"}' }, { ...start, id: 2, content: '[1]' }, from(7, { type: 'dance' })] })).toEqual({ question: '', options: [] })
})

it('keeps the last change of each thing, in whatever order they come', () => {
  const vote = (id: number, who: number, vote: number) => ({ ...from(who, { type: 'vote', key: 'canned,0', vote }), id })
  // The page was loaded after vote 10 was withdrawn. The events of both come later.
  let all: readonly ReturnType<typeof vote>[] = [start, vote(11, 8, -1)]
  for (const one of [vote(10, 8, 1), vote(11, 8, -1)]) all = withChange(all, one)
  expect(all.map((s) => s.id)).toEqual([1, 11])
  all = withChange(withChange(all, vote(13, 9, 1)), vote(12, 7, 1))
  for (let i = 20; i < 40; i++) all = withChange(all, vote(i, 8, i % 2 ? 1 : -1))
  expect(all.map((s) => s.id)).toEqual([1, 12, 13, 39])
  expect(pollOf({ sender_id: 7, submessages: all })!.options[0]!.voters).toEqual([7, 9, 8])
  const asked = (id: number) => ({ ...from(7, { type: 'question', question: `Q${id}` }), id })
  expect(pollOf({ sender_id: 7, submessages: withChange(withChange(all, asked(51)), asked(50)) })!.question).toBe('Q51')
})

it('numbers the options of each person', () => {
  expect(nextNumber({ submessages: [start] }, 7)).toBe(1)
  expect(nextNumber({ submessages: [start, from(7, { type: 'new_option', option: 'A', idx: 4 }), from(8, { type: 'new_option', option: 'B', idx: 9 })] }, 7)).toBe(5)
})

it('writes a poll', () => {
  expect(pollText(' Lunch? ', 'Soup\n\n  Rice ')).toBe('/poll Lunch?\n- Soup\n- Rice')
})
