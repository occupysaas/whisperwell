/** What someone may do in the organization, with Zulip's numbers. */
export const roles = { owner: 100, administrator: 200, moderator: 300, member: 400, guest: 600 } as const

/** The text for a role. */
export function roleName(role: number) {
  const names: Record<number, string> = { 100: 'role.owner', 200: 'role.administrator', 300: 'role.moderator', 600: 'role.guest' }
  return names[role] ?? 'role.member'
}
