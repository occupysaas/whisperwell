import { zulip } from '../api/zulip'
import { lower } from '../i18n'

export type Value = number | { direct_members: number[]; direct_subgroups: number[] }
/** What the pages change. Mentions come with messages. */
export const settings = ['can_manage_group', 'can_add_members_group', 'can_remove_members_group', 'can_join_group', 'can_leave_group'] as const
export type Setting = typeof settings[number]
export type Group = { id: number; name: string; description: string; members: number[]; direct_subgroup_ids: number[]; is_system_group: boolean; deactivated: boolean } & Record<Setting, Value>

export async function loadGroups() {
  const answer = await zulip('get', '/user_groups', { values: { include_deactivated_groups: true } })
  return answer.user_groups as unknown as Group[]
}

const names: Record<string, string> = {
  'role:nobody': 'groups.nobody', 'role:owners': 'groups.owners', 'role:administrators': 'groups.administrators', 'role:moderators': 'groups.moderators',
  'role:fullmembers': 'groups.fullMembers', 'role:members': 'groups.allMembers', 'role:everyone': 'groups.everyone', 'role:internet': 'groups.internet',
}
/** A group's name, translated if the group follows from a role. */
export const groupName = (group: Group, t: (key: string) => string) => (group.is_system_group ? systemGroupName(group.name, t) : group.name)
/** The same by the name alone. Other groups can't have one that begins like these. */
export const systemGroupName = (name: string, t: (key: string) => string) => (Object.hasOwn(names, name) ? t(names[name]!) : name)

/** Who has a setting with this value, one name each. */
export function allowedNames(all: readonly Group[], value: Value, names: Record<number, string>, t: (key: string) => string) {
  const nameOf = (id: number) => {
    const found = all.find((g) => g.id === id)
    return found ? groupName(found, t) : String(id)
  }
  if (typeof value === 'number') return [nameOf(value)]
  const list = [...value.direct_members.map((id) => names[id] ?? String(id)), ...value.direct_subgroups.map(nameOf)]
  return list.length ? list : [t('groups.nobody')]
}

/** The groups that someone can use: not nobody and the internet, which are only values of settings. */
export const useful = (group: Group) => group.name !== 'role:nobody' && group.name !== 'role:internet'

/** The IDs of these groups and all inside them. */
export function within(all: readonly Group[], ids: readonly number[]) {
  const found = new Set(ids)
  for (const id of found) for (const inside of all.find((g) => g.id === id)?.direct_subgroup_ids ?? []) found.add(inside)
  return found
}

/** The IDs of the people in these groups and all inside them. Deactivated ones
 * inside give nobody anything, but a list may start at one. */
export function peopleIn(all: readonly Group[], ids: readonly number[]) {
  const groups = within(all.filter((g) => !g.deactivated || ids.includes(g.id)), ids)
  return new Set(all.filter((g) => groups.has(g.id) && (!g.deactivated || ids.includes(g.id))).flatMap((g) => g.members))
}

const active = (all: readonly Group[], ids: readonly number[]) => ids.filter((id) => !all.find((g) => g.id === id)?.deactivated)
/** Whether someone is in the group, or among the people and groups, of a value. */
export const allows = (all: readonly Group[], value: Value, user: number) => typeof value === 'number'
  ? peopleIn(all, active(all, [value])).has(user)
  : value.direct_members.includes(user) || peopleIn(all, active(all, value.direct_subgroups)).has(user)

/** Whether an administrator may do what one of the settings guards. Whoever manages
 * a group may do all of it, and so does whoever manages every group. The server checks it again. */
export function may(all: readonly Group[], group: Group, user: { id?: number; permissions: readonly string[] }, ...by: Setting[]) {
  if (group.is_system_group || user.id === undefined) return false
  return user.permissions.includes('can_manage_all_groups') || (['can_manage_group', ...by] as Setting[]).some((setting) => allows(all, group[setting], user.id!))
}

export type NameProblem = '' | 'groups.nameLimit' | 'groups.taken'
export function nameProblem(all: readonly Group[], name: string, own?: number): NameProblem {
  if (!name || [...name].length > 100 || /^(@|role:|user:|stream:|channel:)/.test(name)) return 'groups.nameLimit'
  return all.some((g) => g.name === name && g.id !== own) ? 'groups.taken' : ''
}

/** Groups by name, those that follow from roles last. */
export function sorted(list: readonly Group[], locale: string) {
  return [...list].sort((a, b) => Number(a.is_system_group) - Number(b.is_system_group) || (a.is_system_group ? a.id - b.id : a.name.localeCompare(b.name, locale)))
}
export const matches = (text: string, query: string) => lower(text).includes(lower(query.trim()))
