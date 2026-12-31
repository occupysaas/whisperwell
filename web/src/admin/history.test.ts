import { expect, it } from 'vitest'
import en from '../locales/en.json'
import { linesOf, type Entry } from './history'

const t = (key: string) => (en as Record<string, string>)[key] ?? key
const entry = (type: string, action: string, changes: Entry['changes']) => ({ type, action, changes }) as Entry
const lines = (type: string, action: string, ...changes: Entry['changes']) => linesOf(entry(type, action, changes), t, 'en').map((l) => [l.label, l.before, l.after])

it('puts values into words', () => {
  expect(lines('users', 'promoted', { field: 'role', from: { text: '400' }, to: { text: '300' } })).toEqual([['Role', 'Member', 'Moderator']])
  expect(lines('message_settings', 'changed', { field: 'message_content_edit_limit_seconds', from: { text: '600' }, to: null })).toEqual([['How long people can edit them', '10 minutes', 'No limit']])
  expect(lines('message_settings', 'changed', { field: 'message_retention_days', from: null, to: { text: '30' } })).toEqual([['How long messages are kept', 'Forever', '30 days']])
  expect(lines('channels', 'changed', { field: 'message_retention_days', from: null, to: { text: '-1' } })).toEqual([['How long messages are kept', 'As in the organization', 'Forever']])
  expect(lines('presence_settings', 'changed', { field: 'disabled', from: { text: 'false' }, to: { text: 'true' } })).toEqual([['Show who is online', 'On', 'Off']])
  expect(lines('permissions', 'changed', { field: 'can_create_groups', from: { groups: ['role:members'] }, to: { people: ['Mei'], groups: ['Tea'] } })).toEqual([['Create groups', t('groups.allMembers'), 'Mei, Tea']])
  expect(lines('channels', 'changed', { field: 'can_send_message_group', from: { groups: ['role:everyone'] }, to: { people: [], groups: [] } })).toEqual([['Who can write here', t('groups.everyone'), t('groups.nobody')]])
})

it('says that something changed whose value is not kept, or that has no name', () => {
  expect(lines('users', 'changed', { field: 'email', from: null, to: null })).toEqual([['Email address', undefined, undefined]])
  // A permission of the whole server has the same name, and means something else.
  expect(lines('channels', 'changed', { field: 'can_add_subscribers_group', from: { groups: ['a'] }, to: { groups: ['b'] } }, { field: 'folder', from: null, to: { text: '1 x' } })).toEqual([['Another setting', 'a', 'b'], ['Another setting', undefined, '1 x']])
  expect(linesOf(entry('channels', 'changed', [{ field: 'folder', from: null, to: { text: '1' } }]), t, 'en')[0]!.code).toBe('folder')
})

it('leaves names as they are', () => {
  expect(lines('groups', 'changed', { field: 'name', from: { text: 'true' }, to: { text: 'false' } })).toEqual([['Name', 'true', 'false']])
  expect(lines('permissions', 'changed', { field: 'can_create_groups', from: { groups: ['constructor'] }, to: { groups: ['toString'] } })).toEqual([['Create groups', 'constructor', 'toString']])
})

it('leaves out the settings of what is new', () => {
  expect(lines('channels', 'created', { field: 'private', from: null, to: { text: 'true' } }, { field: 'can_send_message_group', from: null, to: { groups: ['role:everyone'] } })).toEqual([])
  expect(lines('subscriptions', 'added', { field: 'user_id', from: null, to: { people: ['Mei'] } })).toEqual([['Person', undefined, 'Mei']])
  expect(lines('messages', 'deleted', { field: 'channel_id', from: { channels: ['Tea'] }, to: null }, { field: 'sender_id', from: { people: ['Mei'] }, to: null })).toEqual([['Channel', undefined, 'Tea'], ['Person', undefined, 'Mei']])
})
