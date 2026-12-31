import { expect, test } from 'vitest'
import { roles } from '../people/roles'
import type { Group } from '../people/groups'
import { accepted, rights, unchanged, type Stream } from './channel'

const groups = [{ id: 2, members: [7], direct_subgroup_ids: [] }] as unknown as Group[]
const channel = { name: 'Maps', invite_only: true, can_add_subscribers_group: 1, can_administer_channel_group: 1, can_subscribe_group: 1, can_remove_subscribers_group: 1 } as Stream

test('administering a private channel does not give access to messages or the right to add people', () => {
  const admin = rights(groups, 7, roles.administrator, { can_add_subscribers_group: 2 })
  expect(admin.forChannel(channel, false)).toEqual({ manage: true, remove: true, join: false, read: false, add: false })
  expect(admin.forChannel(channel, true).add).toBe(true)
  expect(admin.public).toBe(false)
})

test('group membership controls creation and access, except for guests', () => {
  const realm = { can_create_private_channel_group: { direct_members: [], direct_subgroups: [2] } }
  const member = rights(groups, 7, roles.member, realm)
  expect(member.private).toBe(true)
  expect(member.forChannel({ ...channel, can_subscribe_group: 2 }, false)).toMatchObject({ join: true, add: false })
  expect(rights([], 7, roles.member, realm).private).toBe(false)
  expect(rights(groups, 7, roles.guest, realm).private).toBe(false)
})

test('joining must account for every requested person in this channel', () => {
  const answer = { subscribed: { 3: ['Maps'] }, already_subscribed: { 4: ['Maps'] } }
  expect(accepted([3, 4], 'Maps', answer)).toBe(true)
  expect(accepted([3, 4, 5], 'Maps', answer)).toBe(false)
  expect(accepted([3], 'Tea', answer)).toBe(false)
})

test('another edit or archive invalidates a draft, a new member does not', () => {
  expect(unchanged(channel, { ...channel, name: 'Tea' })).toBe(false)
  expect(unchanged(channel, { ...channel, is_archived: true })).toBe(false)
  expect(unchanged(channel, { ...channel, subscriber_count: 5 })).toBe(true)
})
