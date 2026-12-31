import { expect, it } from 'vitest'
import type { Channel, Policy } from '../live/live'
import type { Message } from '../messages/message'
import { textOf, wants } from './rules'

const usual = { enable_desktop_notifications: true, enable_followed_topic_desktop_notifications: true, enable_stream_desktop_notifications: false, enable_sounds: false, enable_followed_topic_audible_notifications: false, enable_stream_audible_notifications: false, wildcard_mentions_notify: true, enable_followed_topic_wildcard_mentions_notify: true, notification_sound: 'zulip' }
const channel = { id: 1, name: 'Lobby', subscribed: true, muted: false, pinned: false }
const all = ['stream_wildcard_mentioned', 'wildcard_mentioned']
const [plain, muted, unmuted, followed] = [0, 1, 2, 3] as const

it.each<[string, boolean, string[], Policy, Partial<Channel>, object]>([
  ['alert word, muted channel', true, ['has_alert_word'], plain, { muted: true }, {}],
  ['alert word, off', false, ['has_alert_word'], plain, {}, { enable_desktop_notifications: false }],
  ['usual message', false, [], plain, {}, {}],
  ['mention', true, ['mentioned'], plain, {}, {}],
  ['mention that was read', false, ['mentioned', 'read'], plain, {}, {}],
  ['mention, switched off', false, ['mentioned'], plain, {}, { enable_desktop_notifications: false }],
  ['mention in a muted topic', true, ['mentioned'], muted, {}, {}],
  ['mention in a muted channel', true, ['mentioned'], plain, { muted: true }, {}],
  ['@all', true, all, plain, {}, {}],
  ['@topic', true, ['topic_wildcard_mentioned'], plain, {}, {}],
  ['@all, switched off', false, all, plain, {}, { wildcard_mentions_notify: false }],
  ['@all with mentions switched off', false, all, plain, {}, { enable_desktop_notifications: false }],
  ['@all, only in this channel', true, all, plain, { wildcards: true }, { wildcard_mentions_notify: false }],
  ['@all, not in this channel', false, all, plain, { wildcards: false }, {}],
  ['@all in a muted topic', false, all, muted, { wildcards: true }, {}],
  ['@all in a muted channel', false, all, plain, { muted: true }, {}],
  ['@all in a muted channel that wants it', true, all, plain, { muted: true, wildcards: true }, {}],
  ['@all in a followed topic', true, all, followed, {}, { wildcard_mentions_notify: false, enable_followed_topic_desktop_notifications: false }],
  ['@all in a followed topic, switched off', false, all, followed, {}, { wildcard_mentions_notify: false, enable_followed_topic_desktop_notifications: false, enable_followed_topic_wildcard_mentions_notify: false }],
  ['followed topic', true, [], followed, { muted: true }, {}],
  ['followed topic, switched off', false, [], followed, {}, { enable_followed_topic_desktop_notifications: false }],
  ['every message', true, [], plain, {}, { enable_stream_desktop_notifications: true }],
  ['every message, not in this channel', false, [], plain, { screen: false }, { enable_stream_desktop_notifications: true }],
  ['every message of this channel', true, [], plain, { screen: true }, {}],
  ['every message, muted topic', false, [], muted, { screen: true }, {}],
  ['every message, muted channel', false, [], plain, { screen: true, muted: true }, {}],
  ['every message, unmuted topic', true, [], unmuted, { screen: true, muted: true }, {}],
])('%s: %s', (_, wanted, flags, policy, more, settings) => {
  const message = { id: 1, type: 'stream', sender_id: 2, flags } as unknown as Message
  expect(wants('screen', message, { me: 1, settings: { ...usual, ...settings }, channel: { ...channel, ...more }, policy })).toBe(wanted)
  expect(wants('screen', { ...message, sender_id: 1 }, { me: 1, settings: usual, channel, policy })).toBe(false)
})

it('has switches of its own for the sound', () => {
  const direct = { id: 1, type: 'private', sender_id: 2, flags: [] } as unknown as Message
  const about = { me: 1, policy: plain }
  expect(wants('screen', direct, { ...about, settings: usual })).toBe(true)
  expect(wants('sound', direct, { ...about, settings: usual })).toBe(false)
  expect(wants('sound', direct, { ...about, settings: { ...usual, enable_sounds: true } })).toBe(true)
  expect(wants('sound', direct, { ...about, settings: { ...usual, enable_sounds: true, notification_sound: 'none' } })).toBe(false)
})

it('puts a message in one line', () => {
  expect(textOf('<p>Hi <span class="user-mention">@Ada</span> <span class="emoji emoji-1f44d" title="thumbs up">:thumbs_up:</span></p>\n<p>Lunch &lt;now&gt;?</p>', 'File')).toBe('Hi @Ada 👍 Lunch <now>?')
  expect(textOf('<div class="spoiler-block"><div class="spoiler-header"><p>The end</p></div><div class="spoiler-content" aria-hidden="true"><p>They win</p></div></div>', 'File')).toBe('The end …')
  expect(textOf('<p>Is <math xmlns="http://www.w3.org/1998/Math/MathML"><semantics><mrow><mi>lunch</mi><mo>&lt;</mo></mrow><annotation encoding="application/x-tex">lunch &lt;</annotation></semantics></math> so?</p>', 'File')).toBe('Is lunch < so?')
  expect(textOf('<blockquote><p>Old</p></blockquote><p>New</p>', 'File')).toBe('New')
  expect(textOf('<blockquote><p>Old</p></blockquote>', 'File')).toBe('Old')
  expect(textOf('<div class="message_inline_image"><img src="/x"></div>', 'File')).toBe('File')
  expect([...textOf(`<p>${'👍'.repeat(300)}</p>`, 'File')]).toHaveLength(200)
})
