import type { Schemas } from '../api/client'
import { formats } from '../bots/bots'
import { systemGroupName } from '../people/groups'
import { permissionLabels } from '../people/permissions'
import { roleName } from '../people/roles'
import { daysName, limitName } from './limits'

export type Entry = Schemas['HistoryEntry']
type Value = Schemas['HistoryValue'] | null

/** What the list can be narrowed to, named like the tabs where it is changed. */
export const kinds = {
  people: 'people.title', invitations: 'invitations.title', groups: 'groups.title', channels: 'nav.channels',
  permissions: 'groups.permissions', messages: 'messages.title', exports: 'export.title', signIn: 'signIn.settings',
} as const

const actions: Record<string, string> = {
  created: 'history.created', deleted: 'history.deleted', added: 'history.added', removed: 'history.removed',
  enabled: 'history.turnedOn', disabled: 'history.turnedOff', limited: 'history.limited',
}
export const actionName = (action: string) => actions[action] ?? 'history.changed'
/** What a kind is mostly about. For anything else, the name in the log says what it is. */
const usual = ['users', 'invitations', 'groups', 'group_members', 'group_groups', 'channels', 'subscriptions', 'permissions', 'presence_settings', 'messages', 'message_settings', 'exports', 'sign_in_settings']
export const unusual = (type: string) => (usual.includes(type) ? undefined : type)

const fields: Record<string, string> = {
  name: 'field.name', description: 'field.description', email: 'signIn.email', password: 'signIn.password', apiKey: 'bots.key', role: 'people.role',
  user_id: 'field.person', invited_by: 'field.person', sender_id: 'field.person', inside: 'groups.group', groups: 'groups.title', channels: 'nav.channels', channel_id: 'switch.channel',
  private: 'channels.private', shared_history: 'channels.history', is_default: 'channels.default', message_retention_days: 'retention.label',
  can_send_message_group: 'channels.writers', can_move_messages_out_of_channel_group: 'channels.moveOut', can_move_messages_within_channel_group: 'channels.moveWithin',
  can_manage_group: 'groups.canManage', can_add_members_group: 'groups.canAdd', can_remove_members_group: 'groups.canRemove', can_join_group: 'groups.canJoin', can_leave_group: 'groups.canLeave',
  allow_message_editing: 'messageSettings.edit', message_content_edit_limit_seconds: 'messageSettings.editLimit', message_content_delete_limit_seconds: 'messageSettings.deleteLimit',
  move_messages_within_stream_limit_seconds: 'messageSettings.within', move_messages_between_streams_limit_seconds: 'messageSettings.between',
  allow_private_data_export: 'preferences.export', message_edit_history_visibility_policy: 'messageSettings.versions', message_content_allowed_in_email_notifications: 'messageSettings.emailText',
  inline_url_embed_preview: 'messageSettings.links', address: 'bots.service', format: 'bots.format', command: 'bots.command',
  passwords: 'signIn.allow', administrator_groups: 'signIn.admins', groups_provider: 'signIn.decides', provider_group: 'signIn.providerGroup',
}
/** Those that a channel has too, with the same meaning. */
const inChannels = ['can_resolve_topics_group', 'can_delete_any_message_group', 'can_delete_own_message_group']
/** Texts that people chose, which can also be the word "true". */
const chosen = ['name', 'description', 'provider_group', 'groups_provider', 'administrator_groups', 'provider', 'url', 'pattern', 'command']
function labelOf(type: string, field: string) {
  if (type === 'presence_settings') return 'permissions.presence'
  if (type === 'permissions' || inChannels.includes(field)) return permissionLabels[field] ?? 'history.other'
  return fields[field] ?? 'history.other'
}
const versions: Record<string, string> = { all: 'messageSettings.versionsAll', moves: 'messageSettings.versionsMoves', none: 'messageSettings.versionsNone' }

/** A value in words, or undefined for one that has none here. */
function valueName(type: string, field: string, value: Value, t: (key: string) => string, locale: string) {
  const forever = field === 'message_retention_days' ? 'retention.forever' : field.endsWith('_limit_seconds') ? 'messageSettings.noLimit' : undefined
  if (!value) return forever && t(type === 'channels' ? 'history.asOrganization' : forever)
  const { text } = value
  if (text === undefined) {
    const list = [...value.people ?? [], ...(value.groups ?? []).map((name) => systemGroupName(name, t)), ...value.channels ?? []]
    return list.length ? new Intl.ListFormat(locale, { type: 'unit' }).format(list) : t('groups.nobody')
  }
  if ((text === 'true' || text === 'false') && !chosen.includes(field)) return t(text === 'true' ? 'history.on' : 'history.off')
  if (field === 'format') return formats.find((f) => f.value === text)?.label
  if (field === 'role') return t(roleName(Number(text)))
  if (field === 'message_retention_days') return Number(text) < 0 ? t(forever!) : daysName(Number(text), locale)
  if (forever) return limitName(Number(text), locale)
  if (field === 'message_edit_history_visibility_policy') return t(versions[text] ?? 'history.other')
  return text
}

/** `code` is the name of a setting that has none in words, as programs know it. */
export interface Line { label: string; code?: string; before?: string; after?: string }

/** What an entry changed. A new channel has all its settings in the log, which nobody asks for: of what was made or deleted, only whom and what it was about. */
export function linesOf(entry: Entry, t: (key: string) => string, locale: string): Line[] {
  const all = entry.action !== 'created' && entry.action !== 'deleted'
  const lines: Line[] = []
  for (const { field, from, to } of entry.changes) {
    if (field === 'active' || (entry.type === 'users' && field === 'name' && !all)) continue
    const about = [from, to].some((v) => v && v.text === undefined) && !field.startsWith('can_')
    if (!all && !about && field !== 'role') continue
    const label = labelOf(entry.type, field)
    const code = label === 'history.other' ? field : undefined
    if (!from && !to) {
      lines.push({ label: t(label), code })
      continue
    }
    let [before, after] = [from, to]
    if (entry.type === 'presence_settings') [before, after] = [to, from] // it says that it's off
    const changed = entry.action !== 'added' && entry.action !== 'removed' && all
    const only = valueName(entry.type, field, from ?? to, t, locale)
    lines.push(changed ? { label: t(label), code, before: valueName(entry.type, field, before, t, locale), after: valueName(entry.type, field, after, t, locale) } : { label: t(label), code, after: only })
  }
  return lines
}
