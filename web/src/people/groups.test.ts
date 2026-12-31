import { expect, it } from 'vitest'
import { may, nameProblem, peopleIn, within, type Group } from './groups'
import { held, permissionLabels } from './permissions'

const group = (id: number, more: Partial<Group>): Group => ({
  id, name: `Group ${id}`, description: '', members: [], direct_subgroup_ids: [], is_system_group: false, deactivated: false,
  can_manage_group: 1, can_add_members_group: 1, can_remove_members_group: 1, can_join_group: 1, can_leave_group: 1, ...more,
})
const all = [
  group(1, { name: 'role:nobody', is_system_group: true }),
  group(2, { members: [10], direct_subgroup_ids: [3] }),
  group(3, { members: [11], direct_subgroup_ids: [4] }),
  group(4, { members: [12, 10] }),
  group(5, { can_manage_group: 3, can_add_members_group: { direct_members: [13], direct_subgroups: [] } }),
]

it('finds groups and people at any depth', () => {
  expect([...within(all, [2])].sort()).toEqual([2, 3, 4])
  expect([...peopleIn(all, [2])].sort()).toEqual([10, 11, 12])
})

it('knows who may do what', () => {
  const crew = all[4]!
  const can = (id: number, ...by: Parameters<typeof may>[3][]) => may(all, crew, { id, permissions: [] }, ...by)
  expect(can(12)).toBe(true) // through a group inside the one that manages
  expect(can(13)).toBe(false)
  const without = all.map((g) => (g.id === 4 ? { ...g, deactivated: true } : g))
  expect(may(without, crew, { id: 12, permissions: [] })).toBe(false)
  expect(can(13, 'can_add_members_group')).toBe(true)
  expect(can(13, 'can_remove_members_group')).toBe(false)
  expect(may(all, crew, { id: 99, permissions: ['can_manage_all_groups'] })).toBe(true)
  expect(may(all, all[0]!, { id: 99, permissions: ['can_manage_all_groups'] })).toBe(false)
})

it('checks names like the server', () => {
  for (const name of ['', '@Crew', 'role:x', 'channel:x', 'a'.repeat(101)]) expect(nameProblem(all, name)).toBe('groups.nameLimit')
  expect(nameProblem(all, 'Group 2')).toBe('groups.taken')
  expect(nameProblem(all, 'Group 2', 2)).toBe('')
  expect(nameProblem(all, 'group 2')).toBe('')
})

it('shows the custom emoji permission and checks its group', () => {
  const name = 'can_add_custom_emoji_group'
  const permissions = [{ name, value: 2, owners: false, everyone: false, nobody: true }]
  expect(permissionLabels[name]).toBe('permissions.addEmoji')
  expect(held(permissions, all, 12)).toEqual([name])
  expect(held(permissions, all, 99)).toEqual([])
})
