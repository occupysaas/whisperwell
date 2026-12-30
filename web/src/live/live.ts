import { defineStore } from 'pinia'
import { computed, onScopeDispose, ref, watch } from 'vue'
import { zulip, ZulipError } from '../api/zulip'
import { useSessionStore } from '../stores/session'
import { follow, type LiveEvent } from './queue'

export interface Channel { id: number; name: string; subscribed: boolean }
interface RawChannel { stream_id: number; name: string }
interface RawPerson { user_id: number; full_name?: string }
interface State {
  subscriptions: RawChannel[]
  unsubscribed: RawChannel[]
  never_subscribed: RawChannel[]
  realm_users: RawPerson[]
  realm_non_active_users: RawPerson[]
}
export interface Listener {
  event: (event: LiveEvent) => void
  /** The state began again after a break. Events of that time are missing. */
  restarted: () => void
}

const kinds = ['message', 'update_message_flags', 'subscription', 'stream', 'realm_user']

/** What the server says as it happens, for the whole app. */
export const useLiveStore = defineStore('live', () => {
  const session = useSessionStore()
  /** Whether the state has come. */
  const ready = ref(false)
  const connected = ref(true)
  const channels = ref(new Map<number, Channel>())
  const people = ref(new Map<number, string>())
  const me = computed(() => session.user?.userId ?? 0)
  const listeners = new Set<Listener>()

  function start(state: State) {
    const sorted = (list: RawChannel[], subscribed: boolean) => list.map((c) => [c.stream_id, { id: c.stream_id, name: c.name, subscribed }] as const)
    channels.value = new Map([...sorted(state.never_subscribed, false), ...sorted(state.unsubscribed, false), ...sorted(state.subscriptions, true)])
    people.value = new Map([...state.realm_non_active_users, ...state.realm_users].map((p) => [p.user_id, p.full_name ?? '']))
    const again = ready.value
    ready.value = true
    if (again) for (const listener of listeners) listener.restarted()
  }

  const put = (list: RawChannel[], subscribed?: boolean) => {
    for (const c of list) channels.value.set(c.stream_id, { id: c.stream_id, name: c.name, subscribed: subscribed ?? channels.value.get(c.stream_id)?.subscribed ?? false })
  }
  function apply(event: LiveEvent) {
    const kind = `${event.type} ${event.op}`
    if (kind === 'subscription add') put(event.subscriptions as RawChannel[], true)
    else if (kind === 'subscription remove') put(event.subscriptions as RawChannel[], false)
    else if (kind === 'stream create') put(event.streams as RawChannel[])
    else if (kind === 'stream delete') for (const c of event.streams as RawChannel[]) channels.value.delete(c.stream_id)
    else if (kind === 'stream update' && event.property === 'name') {
      const channel = channels.value.get(event.stream_id as number)
      if (channel) channel.name = event.value as string
    } else if (kind === 'realm_user add' || kind === 'realm_user update') {
      const person = event.person as RawPerson
      if (person.full_name !== undefined) people.value.set(person.user_id, person.full_name)
    }
    for (const listener of listeners) listener.event(event)
  }

  let stop: AbortController | undefined
  watch(() => (session.status === 'signedIn' ? me.value : 0), (person) => {
    stop?.abort()
    ready.value = false
    connected.value = true
    channels.value = new Map()
    people.value = new Map()
    if (!person) return
    stop = new AbortController()
    void follow<State>({
      register: async (signal) => {
        const answer = await zulip('post', '/register', { signal, values: { event_types: kinds, apply_markdown: true, client_gravatar: false, include_subscribers: 'false', client_capabilities: { empty_topic_name: true } as object as Record<string, never> } })
        return { queue: answer.queue_id!, last: answer.last_event_id!, state: answer as unknown as State }
      },
      events: async (queue, last, wait, signal) => (await zulip('get', '/events', { signal, values: { queue_id: queue, last_event_id: last, dont_block: !wait } })).events as LiveEvent[],
    }, {
      started: start,
      event: apply,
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

  /** Listens until the component goes away. */
  function listen(listener: Listener) {
    listeners.add(listener)
    onScopeDispose(() => listeners.delete(listener))
  }

  return { ready, connected, channels, people, me, listen }
})
