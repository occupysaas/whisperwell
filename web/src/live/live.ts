import { moveOf } from '../messages/move'
import { defineStore } from 'pinia'
import { computed, onScopeDispose, ref, shallowRef, triggerRef, watch } from 'vue'
import { zulip, ZulipError } from '../api/zulip'
import { narrowOf, others, viewOf, type View } from '../messages/addresses'
import { isRead, type Message } from '../messages/message'
import { forgetPrograms, hearPrograms } from '../messages/programs'
import { inOrder, reminderOf, scheduledOf, type RawReminder, type RawScheduled, type Reminder, type Scheduled } from '../scheduled/scheduled'
import type { RawDraft } from '../writing/sync'
import { statusAfter, type RawStatus, type Status } from './statuses'
import { loadGroups, type Group, type Value } from '../people/groups'
import { useSessionStore } from '../stores/session'
import { reportPresence } from './presence'
import type { Site } from '../people/profile'
import { useSaving } from './saving'
import { usualTimes, useTypists } from './typing'
import { placeOf } from '../writing/drafts'
import { follow, type LiveEvent } from './queue'
import { UnreadMessages } from './unread'

export interface Channel { id: number; name: string; subscribed: boolean; muted: boolean; pinned: boolean; archived?: boolean; private?: boolean; screen?: boolean | null; sound?: boolean | null; email?: boolean | null; wildcards?: boolean | null; send?: Value; topics?: string; deleteAny?: Value; deleteOwn?: Value; administer?: Value; moveOut?: Value; moveWithin?: Value; resolve?: Value }
export interface Topic { name: string; last: number }
export interface Conversation { people: number[]; last: number }
/** What someone wants of a topic. */
export const policies = { usual: 0, muted: 1, unmuted: 2, followed: 3 } as const
export type Policy = (typeof policies)[keyof typeof policies]
export interface RawChannel { stream_id: number; name: string; is_muted?: boolean; pin_to_top?: boolean; is_archived?: boolean; invite_only?: boolean; desktop_notifications?: boolean | null; audible_notifications?: boolean | null; email_notifications?: boolean | null; wildcard_mentions_notify?: boolean | null; can_send_message_group?: Value; can_delete_any_message_group?: Value; can_delete_own_message_group?: Value; topics_policy?: string; can_administer_channel_group?: Value; can_move_messages_out_of_channel_group?: Value; can_move_messages_within_channel_group?: Value; can_resolve_topics_group?: Value }
interface RawPerson { is_bot?: boolean; bot_owner_id?: number | null; role?: number; user_id: number; full_name?: string; is_active?: boolean; avatar_url?: string | null }
interface RawTopic { stream_id: number; topic_name: string; visibility_policy: Policy }
interface RawUnread {
  pms: { other_user_id: number; unread_message_ids: number[] }[]
  huddles: { user_ids_string: string; unread_message_ids: number[] }[]
  streams: { stream_id: number; topic: string; unread_message_ids: number[] }[]
  old_unreads_missing: boolean
}
interface State {
  realm_presence_disabled: boolean
  muted_users?: { id: number }[]
  realm_default_external_accounts?: Record<string, Site>
  server_presence_offline_threshold_seconds?: number
  server_presence_ping_interval_seconds: number
  server_typing_started_expiry_period_milliseconds?: number
  server_typing_started_wait_period_milliseconds?: number
  server_typing_stopped_wait_period_milliseconds?: number
  subscriptions: RawChannel[]
  unsubscribed: RawChannel[]
  never_subscribed: RawChannel[]
  realm_users: RawPerson[]
  realm_non_active_users: RawPerson[]
  /** The server's own bots, such as the one that says welcome. */
  cross_realm_bots: RawPerson[]
  user_topics: RawTopic[]
  recent_private_conversations: { user_ids: number[]; max_message_id: number }[]
  unread_msgs: RawUnread
  realm_user_groups: Group[]
  user_settings: Record<string, unknown>
  alert_words: string[]
  scheduled_messages?: RawScheduled[]
  reminders?: RawReminder[]
  drafts?: RawDraft[]
  user_status: Record<string, RawStatus>
  max_message_id: number
  max_message_length: number
  max_file_upload_size_mib: number
  server_emoji_data_url: string
  realm_emoji: Record<string, OwnEmoji>
}
/** An emoji that someone added here. */
export interface OwnEmoji { id: string; name: string; source_url: string; deactivated: boolean }
export interface Listener {
  event: (event: LiveEvent) => void
  /** The state began again after a break. Events of that time are missing. */
  restarted: () => void
}

/** The messages that an event says are gone. */
export const deletedIn = (event: LiveEvent) => (event.message_ids as number[] | undefined) ?? [event.message_id as number]

const kinds = ['realm', 'realm_user_groups', 'user_group', 'message', 'update_message_flags', 'subscription', 'stream', 'realm_user', 'user_topic', 'recent_private_conversations', 'user_settings', 'reaction', 'submessage', 'realm_emoji', 'update_message', 'delete_message', 'default_streams', 'alert_words', 'user_status', 'custom_profile_fields', 'muted_users', 'realm_export', 'realm_export_consent', 'typing', 'scheduled_messages', 'reminders', 'drafts', 'whisperwell_slack']

/** What the server says as it happens, for the whole app. */
export const useLiveStore = defineStore('live', () => {
  const session = useSessionStore()
  /** Whether the state has come. */
  const ready = ref(false)
  const connected = ref(true)
  const channels = ref(new Map<number, Channel>())
  const people = ref(new Map<number, string>())
  /** What people say that they are doing. */
  const statuses = ref(new Map<number, Status>())
  function changeStatus(person: number, change: RawStatus) {
    const now = statusAfter(statuses.value.get(person), change)
    if (now) statuses.value.set(person, now)
    else statuses.value.delete(person)
  }
  /** Addresses of the pictures that people chose. */
  const pictures = ref(new Map<number, string>())
  function setPicture(person: number, address?: string | null) {
    // The server draws one for whoever has none. We show a letter instead.
    if (address && !address.includes('/user-')) pictures.value.set(person, address)
    else pictures.value.delete(person)
  }
  /** When others were last active, in seconds, and who is here now. */
  const seen = ref(new Map<number, number>())
  const online = ref(new Set<number>())
  let away = 140 // seconds without a report
  function hearPresence(heard?: Map<number, number>, now = 0) {
    if (!heard) seen.value = new Map()
    else for (const [id, at] of heard) if (id !== me.value && active.value.has(id)) seen.value.set(id, at)
    online.value = new Set([...seen.value].filter(([, at]) => now - at < away).map(([id]) => id))
  }
  /** Who is writing, and how programs time it. */
  const typingTimes = ref(usualTimes)
  const typists = useTypists(() => typingTimes.value)
  function hearTyping(event: LiveEvent) {
    const { user_id: person } = event.sender as { user_id: number }
    if (person === me.value) return
    const view: View = event.message_type === 'stream' ? { kind: 'channel', channel: event.stream_id as number, topic: event.topic as string }
      : { kind: 'direct', people: others((event.recipients as { user_id: number }[]).map((p) => p.user_id), me.value) }
    typists[event.op === 'start' ? 'start' : 'stop'](placeOf(view, me.value), person)
  }
  const typing = (view: View) => settings.value.receives_typing_notifications === false ? [] : typists.at(placeOf(view, me.value)).filter((id) => active.value.has(id) && !muted.value.has(id))
  /** People whose messages this person doesn't want to see. */
  const muted = ref(new Set<number>())
  /** Hidden messages that this person wanted to see all the same. */
  const revealed = ref(new Set<number>())
  const isHidden = (m: { id: number; sender_id: number }) => muted.value.has(m.sender_id) && !revealed.value.has(m.id)
  function hearMuted(list: { id: number }[]) {
    muted.value = new Set(list.map((p) => p.id))
    revealed.value = new Set()
  }
  /** The event says when it's done. Events are in order, and answers may not be. */
  const mute = (id: number, on: boolean) => zulip(on ? 'post' : 'delete', '/users/me/muted_users/{muted_user_id}', { path: { muted_user_id: id } })
  /** Sites where people have an account, for their profiles. */
  const sites = shallowRef<Record<string, Site>>({})
  /** All bots, and the server's own among them. */
  const bots = ref(new Set<number>())
  const serverBots = ref(new Set<number>())
  /** Whose accounts are on. */
  const active = ref(new Set<number>())
  /** The bots that this person owns. */
  const ownBots = ref(new Set<number>())
  const topicPolicies = ref(new Map<string, Policy>())
  const unread = shallowRef(new UnreadMessages())
  /** Whether there is more unread than the server says at the start. */
  const unreadMissing = ref(false)
  const conversations = ref(new Map<string, Conversation>())
  /** The topics that are known, by channel and by name in small letters. */
  const topics = ref(new Map<number, Map<string, Topic>>())
  /** The channels whose topics are all known. */
  const complete = ref(new Set<number>())
  const me = computed(() => session.user?.userId ?? 0)
  const role = ref<number>()
  const realm = ref<Record<string, unknown>>({})
  const groups = shallowRef<Group[]>([])
  /** By their number. */
  const ownEmoji = shallowRef<Record<string, OwnEmoji>>({})
  const settings = ref<Record<string, unknown>>({})
  /** Changes one of the person's settings, or one of the organization's. */
  const own = useSaving((name, value) => zulip('patch', '/settings', { values: { [name]: value } as object }))
  const shared = useSaving((name, value) => zulip('patch', '/realm', { values: { [name]: value } as object }))
  const alertWords = shallowRef<string[]>([])
  /** What this person wants to send later, the next first. */
  const scheduled = shallowRef<Scheduled[]>([])
  function hearScheduled(event: LiveEvent) {
    const changed = (event.scheduled_messages ?? (event.scheduled_message ? [event.scheduled_message] : [])) as RawScheduled[]
    const gone = new Set([event.scheduled_message_id as number, ...changed.map((m) => m.scheduled_message_id)])
    scheduled.value = inOrder([...scheduled.value.filter((m) => !gone.has(m.id)), ...changed.map((m) => scheduledOf(m, me.value))])
  }
  /** The drafts on the server when the events began. */
  const drafts = shallowRef<RawDraft[]>()
  const reminders = shallowRef<Reminder[]>([])
  const hearReminders = (event: LiveEvent) => (reminders.value = inOrder([...reminders.value.filter((r) => r.id !== event.reminder_id), ...((event.reminders ?? []) as RawReminder[]).map(reminderOf)]))
  /** Counts the events about reminders, and the requests for them. Only the last request counts. */
  let remindersHeard = 0
  let remindersAsked = 0
  /** Asks again what the bot would say, when someone may not read a message any more or it changed. */
  async function renewReminders(event: LiveEvent) {
    const ids = event.type === 'delete_message' ? deletedIn(event) : event.type === 'update_message' ? event.message_ids as number[] : undefined
    const lost = (event.type === 'subscription' && event.op === 'remove') || (event.type === 'stream' && event.op === 'delete')
    if (event.type === 'reminders') remindersHeard++
    if (!reminders.value.length || !(lost || ids?.some((id) => reminders.value.some((r) => r.message === id)))) return
    const mine = ++remindersAsked
    const heard = remindersHeard
    const person = me.value
    // Until the answer comes, and without one, nothing of the message shows.
    if (event.type !== 'update_message') reminders.value = reminders.value.map((r) => (lost || ids?.includes(r.message) ? { ...r, html: '' } : r))
    try {
      const all = await zulip('get', '/reminders', {})
      if (mine !== remindersAsked || person !== me.value) return
      if (heard === remindersHeard) reminders.value = inOrder((all.reminders as RawReminder[]).map(reminderOf))
      else void renewReminders(event) // one came or went meanwhile
    } catch {
      // They are right again when the page loads.
    }
  }
  /** Adds or removes a word to watch for. Says whether the server took it. */
  async function changeAlertWords(way: 'post' | 'delete', word: string) {
    try {
      const person = me.value
      const answer = await zulip(way, '/users/me/alert_words', { values: { alert_words: [word] } })
      if (me.value === person) alertWords.value = answer.alert_words ?? []
      return true
    } catch {
      return false
    }
  }
  const limits = ref({ text: 10_000, file: 0, emoji: '' })
  /** Where events come from. A message that is sent with it can be told apart. */
  let queue: string | undefined
  /** The newest message that this page knows of. */
  let newest = 0
  const listeners = new Set<Listener>()

  /** What the app keeps of a channel. */
  const channelOf = (c: RawChannel, before?: Channel): Channel => ({
    id: c.stream_id, name: c.name || before?.name || '', subscribed: before?.subscribed ?? false,
    muted: c.is_muted ?? before?.muted ?? false, pinned: c.pin_to_top ?? before?.pinned ?? false,
    screen: c.desktop_notifications ?? before?.screen, sound: c.audible_notifications ?? before?.sound, email: c.email_notifications ?? before?.email, wildcards: c.wildcard_mentions_notify ?? before?.wildcards,
    archived: c.is_archived ?? before?.archived, private: c.invite_only ?? before?.private, send: c.can_send_message_group ?? before?.send, topics: c.topics_policy ?? before?.topics,
    administer: c.can_administer_channel_group ?? before?.administer, resolve: c.can_resolve_topics_group ?? before?.resolve,
    moveOut: c.can_move_messages_out_of_channel_group ?? before?.moveOut, moveWithin: c.can_move_messages_within_channel_group ?? before?.moveWithin,
    deleteAny: c.can_delete_any_message_group ?? before?.deleteAny, deleteOwn: c.can_delete_own_message_group ?? before?.deleteOwn,
  })

  function start(state: State) {
    role.value = state.realm_users.find(p => p.user_id === me.value)?.role
    realm.value = Object.fromEntries(Object.entries(state).filter(([key]) => /^realm_(can_|move_messages_|allow_message_editing|message_content_|message_edit_history_|presence_disabled|url$)/.test(key)).map(([key, value]) => [key.slice(6), value]))
    const sorted = (list: RawChannel[], subscribed: boolean) => list.map((c) => [c.stream_id, { ...channelOf(c), subscribed }] as const)
    groups.value = state.realm_user_groups ?? []
    ownEmoji.value = state.realm_emoji ?? {}
    alertWords.value = state.alert_words ?? []
    reminders.value = inOrder((state.reminders ?? []).map(reminderOf))
    scheduled.value = inOrder((state.scheduled_messages ?? []).map((m) => scheduledOf(m, me.value)))
    statuses.value = new Map()
    for (const [id, status] of Object.entries(state.user_status ?? {})) changeStatus(Number(id), status)
    settings.value = state.user_settings ?? {}
    own.start(settings.value)
    shared.start(realm.value)
    limits.value = { text: state.max_message_length, file: state.max_file_upload_size_mib, emoji: state.server_emoji_data_url }
    newest = Math.max(newest, state.max_message_id ?? 0)
    channels.value = new Map([...sorted(state.never_subscribed, false), ...sorted(state.unsubscribed, false), ...sorted(state.subscriptions, true)])
    people.value = new Map([...state.cross_realm_bots, ...state.realm_non_active_users, ...state.realm_users].map((p) => [p.user_id, p.full_name ?? '']))
    pictures.value = new Map()
    for (const p of [...state.realm_non_active_users, ...state.realm_users]) setPicture(p.user_id, p.avatar_url)
    active.value = new Set(state.realm_users.map((p) => p.user_id))
    seen.value = new Map([...seen.value].filter(([id]) => active.value.has(id)))
    online.value = new Set([...online.value].filter((id) => active.value.has(id)))
    serverBots.value = new Set(state.cross_realm_bots.map((p) => p.user_id))
    bots.value = new Set([...state.cross_realm_bots, ...state.realm_non_active_users, ...state.realm_users].filter((p) => p.is_bot).map((p) => p.user_id))
    sites.value = state.realm_default_external_accounts ?? {}
    hearMuted(state.muted_users ?? [])
    away = state.server_presence_offline_threshold_seconds ?? away
    typists.clear()
    typingTimes.value = { expires: state.server_typing_started_expiry_period_milliseconds ?? usualTimes.expires, repeats: state.server_typing_started_wait_period_milliseconds ?? usualTimes.repeats, stops: state.server_typing_stopped_wait_period_milliseconds ?? usualTimes.stops }
    ownBots.value = new Set(state.realm_users.filter((p) => p.bot_owner_id === me.value).map((p) => p.user_id))
    topicPolicies.value = new Map(state.user_topics.map((s) => [topicKey(s.stream_id, s.topic_name), s.visibility_policy]))
    conversations.value = new Map(state.recent_private_conversations.map((c) => {
      const ids = others(c.user_ids, me.value)
      return [ids.join(), { people: ids, last: c.max_message_id }]
    }))
    topics.value = new Map()
    complete.value = new Set()
    const all = new UnreadMessages()
    const add = (ids: number[], view: View) => ids.forEach((id) => all.add(id, view))
    const { pms, huddles, streams, old_unreads_missing: missing } = state.unread_msgs
    for (const c of pms) add(c.unread_message_ids, { kind: 'direct', people: others([c.other_user_id], me.value) })
    for (const c of huddles) add(c.unread_message_ids, { kind: 'direct', people: others(c.user_ids_string.split(',').map(Number), me.value) })
    for (const c of streams) {
      add(c.unread_message_ids, { kind: 'channel', channel: c.stream_id, topic: c.topic })
      noteTopic(c.stream_id, c.topic, Math.max(...c.unread_message_ids))
    }
    unread.value = all
    for (const { view, newest } of all.places.values()) noteConversation(view, newest)
    unreadMissing.value = missing
    const again = ready.value
    ready.value = true
    drafts.value = state.drafts
    if (again) for (const listener of listeners) listener.restarted()
  }

  const topicKey = (channel: number, topic: string) => `${channel} ${topic.toLowerCase()}`
  const policyOf = (channel: number, topic: string): Policy => topicPolicies.value.get(topicKey(channel, topic)) ?? policies.usual
  /** From an event, or from the answer to a change of one's own, which can come first. */
  function setPolicy(channel: number, topic: string, policy: Policy) {
    if (policy) topicPolicies.value.set(topicKey(channel, topic), policy)
    else topicPolicies.value.delete(topicKey(channel, topic))
  }
  /** Whether a topic is quiet, by itself or because its channel is. */
  function isMuted(channel: number, topic: string) {
    const policy = policyOf(channel, topic)
    return policy === policies.usual ? !!channels.value.get(channel)?.muted : policy === policies.muted
  }
  function noteTopic(channel: number, name: string, last: number) {
    let known = topics.value.get(channel)
    if (!known) topics.value.set(channel, known = new Map())
    if (last > (known.get(name.toLowerCase())?.last ?? 0)) known.set(name.toLowerCase(), { name, last })
  }
  function noteConversation(view: View, last: number) {
    if (view.kind !== 'direct') return
    const key = view.people.join()
    if (last > (conversations.value.get(key)?.last ?? 0)) conversations.value.set(key, { people: view.people, last })
  }
  /** The last request for the topics of each channel. An older answer knows less. */
  const asked = new Map<number, { over: boolean }>()
  /** The topics of a channel as the server has them, with what came meanwhile. */
  async function fetchTopics(channel: number) {
    const mine = { over: false }
    const all = topics.value
    const before = newest
    asked.set(channel, mine)
    try {
      const answer = await zulip('get', '/users/me/{stream_id}/topics', { path: { stream_id: channel }, values: { allow_empty_topic_name: true } })
      if (asked.get(channel) !== mine || all !== topics.value || !channels.value.has(channel)) return // the state began again, or the channel is gone
      const later = [...all.get(channel)?.values() ?? []].filter((one) => one.last > before)
      all.set(channel, new Map())
      for (const one of answer.topics ?? []) noteTopic(channel, one.name!, one.max_id!)
      for (const one of later) noteTopic(channel, one.name, one.last)
      complete.value.add(channel)
    } finally {
      mine.over = true
    }
  }
  /** Asks for all topics of a channel, once. */
  async function loadTopics(channel: number) {
    if (!complete.value.has(channel)) await fetchTopics(channel)
  }
  /** Puts a conversation where it belongs after its newest message is gone. */
  async function renewConversation(key: string, gone: Conversation) {
    const all = conversations.value
    try {
      const { messages } = await zulip('get', '/messages', { values: { narrow: narrowOf({ kind: 'direct', people: gone.people }, me.value), anchor: 'newest', num_before: 1, num_after: 0, client_gravatar: false, apply_markdown: true, allow_empty_topic_name: true } })
      if (all !== conversations.value || all.get(key)?.last !== gone.last) return
      const last = (messages as unknown as Message[]).at(-1)?.id
      if (last) all.set(key, { people: gone.people, last })
      else all.delete(key)
    } catch {
      // It stays where it is until the page loads again.
    }
  }
  function move(event: LiveEvent) {
    const moved = moveOf(event)
    if (!moved) return
    const { ids, channel, topic, from, old, all } = moved
    unread.value.move(ids, channels.value.get(channel)?.subscribed ? { kind: 'channel', channel, topic } : undefined)
    triggerRef(unread)
    const last = topics.value.get(from)?.get(old.toLowerCase())?.last
    // With only some of its messages gone, the topic stays until the server says what is left.
    if (last !== undefined && ids.includes(last)) {
      if (all) topics.value.get(from)?.delete(old.toLowerCase())
      else topics.value.get(from)!.get(old.toLowerCase())!.last = Math.min(...ids) - 1
    }
    noteTopic(channel, topic, ids.reduce((a, b) => Math.max(a, b), 0))
    // A move can merge topics or overtake an answer with larger message numbers.
    for (const id of new Set([channel, from])) {
      if (!channels.value.has(id)) continue
      if (!complete.value.has(id) || asked.get(id)?.over === false || (id === from && last !== undefined && ids.includes(last))) {
        complete.value.delete(id)
        fetchTopics(id).catch(() => {})
      }
    }
  }
  function remove(event: LiveEvent) {
    const ids = deletedIn(event)
    unread.value.remove(ids)
    triggerRef(unread)
    if (event.message_type === 'private') {
      for (const [key, one] of conversations.value) if (ids.includes(one.last)) void renewConversation(key, one)
      return
    }
    const channel = event.stream_id as number
    const last = topics.value.get(channel)?.get((event.topic as string).toLowerCase())?.last
    // An answer on its way can still have the message.
    if ((last !== undefined && ids.includes(last)) || asked.get(channel)?.over === false) fetchTopics(channel).catch(() => {})
  }

  const put = (list: RawChannel[], subscribed?: boolean) => {
    for (const c of list) {
      const before = channels.value.get(c.stream_id)
      channels.value.set(c.stream_id, { ...channelOf(c, before), subscribed: subscribed ?? before?.subscribed ?? false })
    }
  }
  function leave(list: RawChannel[]) {
    for (const c of list) unread.value.leave(c.stream_id)
    triggerRef(unread)
  }
  function arrive(message: Message) {
    newest = Math.max(newest, message.id)
    const view = viewOf(message, me.value)
    if (view.kind === 'direct') noteConversation(view, message.id)
    else noteTopic(view.channel, view.topic!, message.id)
    if (isRead(message) || (view.kind === 'channel' && !channels.value.get(view.channel)?.subscribed)) return
    unread.value.add(message.id, view)
    triggerRef(unread)
  }
  function flag(event: LiveEvent) {
    if (event.flag !== 'read') return
    if (event.all) {
      unread.value.clear()
      unreadMissing.value = false
    } else if (event.op === 'add') unread.value.remove(event.messages as number[])
    else {
      for (const [id, d] of Object.entries(event.message_details as Record<string, { stream_id?: number; topic?: string; user_ids?: number[] }>)) {
        const view: View = d.stream_id === undefined ? { kind: 'direct', people: others(d.user_ids!, me.value) } : { kind: 'channel', channel: d.stream_id, topic: d.topic! }
        unread.value.add(Number(id), view)
        noteConversation(view, Number(id))
      }
    }
    triggerRef(unread)
  }
  function apply(event: LiveEvent) {
    const kind = `${event.type} ${event.op}`
    if (kind === 'realm update_dict') for (const [name, value] of Object.entries(event.data as object)) shared.heard(name, value)
    if (event.type === 'typing') hearTyping(event)
    if (event.type === 'scheduled_messages') hearScheduled(event)
    if (event.type === 'reminders') hearReminders(event)
    if (event.type === 'whisperwell_slack') hearPrograms(event)
    void renewReminders(event)
    if (event.type === 'user_status') changeStatus(event.user_id as number, event as RawStatus)
    if (event.type === 'alert_words') alertWords.value = event.alert_words as string[]
    if (kind === 'realm update') shared.heard(event.property as string, event.value)
    if (kind === 'subscription add') put(event.subscriptions as RawChannel[], true)
    else if (kind === 'subscription remove') {
      put(event.subscriptions as RawChannel[], false)
      leave(event.subscriptions as RawChannel[])
    } else if (kind === 'subscription update') {
      const channel = channels.value.get(event.stream_id as number)
      if (channel && event.property === 'is_muted') channel.muted = event.value as boolean
      if (channel && event.property === 'pin_to_top') channel.pinned = event.value as boolean
      if (channel && event.property === 'desktop_notifications') channel.screen = event.value as boolean | null
      if (channel && event.property === 'audible_notifications') channel.sound = event.value as boolean | null
      if (channel && event.property === 'email_notifications') channel.email = event.value as boolean | null
      if (channel && event.property === 'wildcard_mentions_notify') channel.wildcards = event.value as boolean | null
    }
    else if (kind === 'stream create') put(event.streams as RawChannel[])
    else if (kind === 'stream delete') {
      for (const c of event.streams as RawChannel[]) {
        channels.value.delete(c.stream_id)
        topics.value.delete(c.stream_id)
        complete.value.delete(c.stream_id)
      }
      leave(event.streams as RawChannel[])
    } else if (kind === 'stream update') {
      const channel = channels.value.get(event.stream_id as number)
      if (channel) Object.assign(channel, channelOf({ stream_id: channel.id, name: '', [event.property as string]: event.value }, channel))
    } else if (kind === 'realm_user add' || kind === 'realm_user update') {
      const person = event.person as RawPerson
      if (person.user_id === me.value && person.role !== undefined) {
        role.value = person.role
        session.changeRole(person.role)
      }
      if (person.full_name !== undefined) people.value.set(person.user_id, person.full_name)
      if (person.avatar_url !== undefined) setPicture(person.user_id, person.avatar_url)
      if (person.is_bot) bots.value.add(person.user_id)
      if (person.bot_owner_id === me.value) ownBots.value.add(person.user_id)
      else if (person.bot_owner_id !== undefined) ownBots.value.delete(person.user_id)
      if (person.is_active ?? event.op === 'add') active.value.add(person.user_id)
      else if (person.is_active === false) {
        active.value.delete(person.user_id)
        statuses.value.delete(person.user_id)
        seen.value.delete(person.user_id)
        online.value.delete(person.user_id)
      }
    } else if (event.type === 'muted_users') {
      hearMuted(event.muted_users as { id: number }[])
    } else if (event.type === 'user_topic') {
      const s = event as unknown as RawTopic
      setPolicy(s.stream_id, s.topic_name, s.visibility_policy)
    } else if (event.type === 'message') arrive({ ...(event.message as Message), flags: event.flags as string[] })
    else if (event.type === 'update_message_flags') flag(event)
    else if (event.type === 'update_message') move(event)
    else if (event.type === 'delete_message') remove(event)
    else if (kind === 'realm_emoji update') ownEmoji.value = event.realm_emoji as Record<string, OwnEmoji>
    else if (event.type === 'user_group') void refreshGroups()
    else if (kind === 'user_settings update') {
      own.heard(event.property as string, event.value)
      if (event.property === 'receives_typing_notifications') typists.clear() // nothing said who stopped meanwhile
    }
    for (const listener of listeners) listener.event(event)
  }
  let asking = false
  let changed = false
  /** Groups change in many ways, so they come again as they are. */
  async function refreshGroups() {
    changed = true
    if (asking) return
    asking = true
    const person = me.value
    try {
      while (changed && person === me.value) {
        changed = false
        const all = await loadGroups()
        if (person === me.value) groups.value = all
      }
    } catch {
      // The server checks everything itself.
    } finally {
      asking = false
    }
  }
  /** Shows a message that the server has, if no event brings it. */
  const deliver = (message: Message) => apply({ id: 0, type: 'message', message, flags: message.flags })

  let stop: AbortController | undefined
  watch(() => (session.status === 'signedIn' ? me.value : 0), (person) => {
    stop?.abort()
    ready.value = false
    connected.value = true
    channels.value = new Map()
    people.value = new Map()
    pictures.value = new Map()
    statuses.value = new Map()
    active.value = new Set()
    bots.value = new Set()
    serverBots.value = new Set()
    seen.value = new Map()
    online.value = new Set()
    typists.clear()
    hearMuted([])
    ownBots.value = new Set()
    groups.value = []
    ownEmoji.value = {}
    scheduled.value = []
    reminders.value = []
    forgetPrograms()
    drafts.value = undefined
    settings.value = {}
    own.start(settings.value)
    shared.start({})
    queue = undefined
    newest = 0
    topicPolicies.value = new Map()
    conversations.value = new Map()
    topics.value = new Map()
    complete.value = new Set()
    unread.value = new UnreadMessages()
    unreadMissing.value = false
    if (!person) return
    stop = new AbortController()
    const report = reportPresence(stop.signal, hearPresence)
    let allowed: boolean
    let enabled: boolean
    let interval: number
    void follow<State>({
      register: async (signal) => {
        const answer = await zulip('post', '/register', { signal, values: { event_types: kinds, apply_markdown: true, client_gravatar: false, include_subscribers: 'false', client_capabilities: { empty_topic_name: true, user_settings_object: true, bulk_message_deletion: true, stream_typing_notifications: true } as object as Record<string, never> } })
        queue = answer.queue_id!
        return { queue, last: answer.last_event_id!, state: answer as unknown as State }
      },
      events: async (queue, last, wait, signal) => (await zulip('get', '/events', { signal, values: { queue_id: queue, last_event_id: last, dont_block: !wait } })).events as LiveEvent[],
    }, {
      started(state) {
        allowed = state.realm_presence_disabled === false
        enabled = state.user_settings?.presence_enabled === true
        interval = state.server_presence_ping_interval_seconds
        report(allowed, enabled, interval)
        start(state)
      },
      event(event) {
        if (event.type === 'realm' && event.property === 'presence_disabled') {
          allowed = event.value === false
          report(allowed, enabled, interval)
        }
        if (event.type === 'user_settings' && event.property === 'presence_enabled') {
          enabled = event.value === true
          report(allowed, enabled, interval)
        }
        apply(event)
      },
      connected: (yes) => (connected.value = yes),
      judge: (error) => {
        if (!(error instanceof ZulipError)) return 'again'
        if (error.status === 401) {
          void session.load()
          return 'over'
        }
        return error.status >= 400 && error.status < 500 && error.status !== 429 ? 'gone' : 'again'
      },
    }, stop.signal)
  }, { immediate: true })

  onScopeDispose(() => stop?.abort())

  /** Listens until the component goes away. */
  function listen(listener: Listener) {
    listeners.add(listener)
    onScopeDispose(() => listeners.delete(listener))
  }

  return { groups, ownEmoji, alertWords, scheduled, reminders, drafts, changeAlertWords, settings, saveSetting: own.save, saveRealm: shared.save, limits, sendingFrom: () => ({ queue, newest }), channelOf, deliver, role, realm, ready, connected, channels, people, pictures, statuses, seen, online, typing, typingTimes, muted, mute, revealed, isHidden, sites, bots, serverBots, active, ownBots, me, unread, unreadMissing, conversations, topics, complete, policyOf, setPolicy, isMuted, loadTopics, listen }
})
