import { expect, it } from 'vitest'
import { nextNumber, pollOf, pollText } from './poll'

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

it('numbers the options of each person', () => {
  expect(nextNumber({ submessages: [start] }, 7)).toBe(1)
  expect(nextNumber({ submessages: [start, from(7, { type: 'new_option', option: 'A', idx: 4 }), from(8, { type: 'new_option', option: 'B', idx: 9 })] }, 7)).toBe(5)
})

it('writes a poll', () => {
  expect(pollText(' Lunch? ', 'Soup\n\n  Rice ')).toBe('/poll Lunch?\n- Soup\n- Rice')
})
