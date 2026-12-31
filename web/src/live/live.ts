import { defineStore } from 'pinia'
import { computed, onScopeDispose, ref, shallowRef, triggerRef, watch } from 'vue'
import { zulip, ZulipError } from '../api/zulip'
import { others, viewOf, type View } from '../messages/addresses'
import { isRead, type Message } from '../messages/message'
import { useSessionStore } from '../stores/session'
import { reportPresence } from './presence'
import { follow, type LiveEvent } from './queue'
import { UnreadMessages } from './unread'

export interface Channel { id: number; name: string; subscribed: boolean; muted: boolean; pinned: boolean }
export interface Topic { name: string; last: number }
export interface Conversation { people: number[]; last: number }
/** What someone wants of a topic. */
export const policies = { usual: 0, muted: 1, unmuted: 2, followed: 3 } as const
export type Policy = (typeof policies)[keyof typeof policies]
interface RawChannel { stream_id: number; name: string; is_muted?: boolean; pin_to_top?: boolean }
interface RawPerson { user_id: number; full_name?: string; is_active?: boolean }
interface RawTopic { stream_id: number; topic_name: string; visibility_policy: Policy }
interface RawUnread {
  pms: { other_user_id: number; unread_message_ids: number[] }[]
  huddles: { user_ids_string: string; unread_message_ids: number[] }[]
  streams: { stream_id: number; topic: string; unread_message_ids: number[] }[]
  old_unreads_missing: boolean
}
interface State {
  realm_presence_disabled: boolean
  server_presence_ping_interval_seconds: number
  user_settings: { presence_enabled: boolean }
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
}
export interface Listener {
  event: (event: LiveEvent) => void
  /** The state began again after a break. Events of that time are missing. */
  restarted: () => void
}

const kinds = ['realm', 'user_settings', 'message', 'update_message_flags', 'subscription', 'stream', 'realm_user', 'user_topic', 'recent_private_conversations']

/** What the server says as it happens, for the whole app. */
export const useLiveStore = defineStore('live', () => {
  const session = useSessionStore()
  /** Whether the state has come. */
  const ready = ref(false)
  const connected = ref(true)
  const channels = ref(new Map<number, Channel>())
  const people = ref(new Map<number, string>())
  /** Whose accounts are on. */
  const active = ref(new Set<number>())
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
  const listeners = new Set<Listener>()

  function start(state: State) {
    const sorted = (list: RawChannel[], subscribed: boolean) => list.map((c) => [c.stream_id, { id: c.stream_id, name: c.name, subscribed, muted: !!c.is_muted, pinned: !!c.pin_to_top }] as const)
    channels.value = new Map([...sorted(state.never_subscribed, false), ...sorted(state.unsubscribed, false), ...sorted(state.subscriptions, true)])
    people.value = new Map([...state.cross_realm_bots, ...state.realm_non_active_users, ...state.realm_users].map((p) => [p.user_id, p.full_name ?? '']))
    active.value = new Set(state.realm_users.map((p) => p.user_id))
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
    if (again) for (const listener of listeners) listener.restarted()
  }

  const topicKey = (channel: number, topic: string) => `${channel} ${topic.toLowerCase()}`
  const policyOf = (channel: number, topic: string): Policy => topicPolicies.value.get(topicKey(channel, topic)) ?? policies.usual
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
  /** Asks for all topics of a channel, once. */
  async function loadTopics(channel: number) {
    if (complete.value.has(channel)) return
    const mine = complete.value
    const answer = await zulip('get', '/users/me/{stream_id}/topics', { path: { stream_id: channel }, values: { allow_empty_topic_name: true } })
    if (mine !== complete.value || !channels.value.has(channel)) return // the state began again, or the channel is gone
    for (const topic of answer.topics ?? []) noteTopic(channel, topic.name!, topic.max_id!)
    complete.value.add(channel)
  }

  const put = (list: RawChannel[], subscribed?: boolean) => {
    for (const c of list) {
      const before = channels.value.get(c.stream_id)
      channels.value.set(c.stream_id, { id: c.stream_id, name: c.name || before?.name || '', subscribed: subscribed ?? before?.subscribed ?? false, muted: c.is_muted ?? before?.muted ?? false, pinned: c.pin_to_top ?? before?.pinned ?? false })
    }
  }
  function leave(list: RawChannel[]) {
    for (const c of list) unread.value.leave(c.stream_id)
    triggerRef(unread)
  }
  function arrive(message: Message) {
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
    if (kind === 'subscription add') put(event.subscriptions as RawChannel[], true)
    else if (kind === 'subscription remove') {
      put(event.subscriptions as RawChannel[], false)
      leave(event.subscriptions as RawChannel[])
    } else if (kind === 'subscription update') {
      const channel = channels.value.get(event.stream_id as number)
      if (channel && event.property === 'is_muted') channel.muted = event.value as boolean
      if (channel && event.property === 'pin_to_top') channel.pinned = event.value as boolean
    }
    else if (kind === 'stream create') put(event.streams as RawChannel[])
    else if (kind === 'stream delete') {
      for (const c of event.streams as RawChannel[]) {
        channels.value.delete(c.stream_id)
        topics.value.delete(c.stream_id)
        complete.value.delete(c.stream_id)
      }
      leave(event.streams as RawChannel[])
    } else if (kind === 'stream update' && event.property === 'name') {
      const channel = channels.value.get(event.stream_id as number)
      if (channel) channel.name = event.value as string
    } else if (kind === 'realm_user add' || kind === 'realm_user update') {
      const person = event.person as RawPerson
      if (person.full_name !== undefined) people.value.set(person.user_id, person.full_name)
      if (person.is_active ?? event.op === 'add') active.value.add(person.user_id)
      else if (person.is_active === false) active.value.delete(person.user_id)
    } else if (event.type === 'user_topic') {
      const s = event as unknown as RawTopic
      if (s.visibility_policy) topicPolicies.value.set(topicKey(s.stream_id, s.topic_name), s.visibility_policy)
      else topicPolicies.value.delete(topicKey(s.stream_id, s.topic_name))
    } else if (event.type === 'message') arrive({ ...(event.message as Message), flags: event.flags as string[] })
    else if (event.type === 'update_message_flags') flag(event)
    for (const listener of listeners) listener.event(event)
  }

  let stop: AbortController | undefined
  watch(() => (session.status === 'signedIn' ? me.value : 0), (person) => {
    stop?.abort()
    ready.value = false
    connected.value = true
    channels.value = new Map()
    people.value = new Map()
    active.value = new Set()
    topicPolicies.value = new Map()
    conversations.value = new Map()
    topics.value = new Map()
    complete.value = new Set()
    unread.value = new UnreadMessages()
    unreadMissing.value = false
    if (!person) return
    stop = new AbortController()
    const report = reportPresence(stop.signal)
    let allowed: boolean
    let enabled: boolean
    let interval: number
    void follow<State>({
      register: async (signal) => {
        const answer = await zulip('post', '/register', { signal, values: { event_types: kinds, apply_markdown: true, client_gravatar: false, include_subscribers: 'false', client_capabilities: { empty_topic_name: true } as object as Record<string, never> } })
        return { queue: answer.queue_id!, last: answer.last_event_id!, state: answer as unknown as State }
      },
      events: async (queue, last, wait, signal) => (await zulip('get', '/events', { signal, values: { queue_id: queue, last_event_id: last, dont_block: !wait } })).events as LiveEvent[],
    }, {
      started(state) {
        allowed = state.realm_presence_disabled === false
        enabled = state.user_settings?.presence_enabled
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

  return { ready, connected, channels, people, active, me, unread, unreadMissing, conversations, topics, complete, policyOf, isMuted, loadTopics, listen }
})
