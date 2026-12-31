import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { policies, useLiveStore } from '../live/live'
import { keyOf } from '../live/unread'
import { addressOf, belongs, viewAt, viewOf } from '../messages/addresses'
import type { Message } from '../messages/message'
import { useNames } from '../navigation/names'
import { chosen, ring, show } from './browser'
import { textOf, wants } from './rules'

/** Tells about messages that come while the page is open. */
export function useNotifications() {
  const { t } = useI18n()
  const live = useLiveStore()
  const route = useRoute()
  const router = useRouter()
  const { peopleName, topicName } = useNames()
  /** What is on the screen, by conversation. */
  const shown = new Map<string, Notification>()

  /** Whether the person has the message's conversation before them. */
  function looking(message: Message) {
    const view = route.meta.fills && document.hasFocus() ? viewAt(route.params, route.query)?.view : undefined
    return !!view && belongs(message, view, live.me)
  }
  const unread = (message: Message) => !!live.unread.places.get(keyOf(viewOf(message, live.me)))?.ids.has(message.id)

  async function tell(message: Message) {
    const me = live.me
    const view = viewOf(message, me)
    const channel = view.kind === 'channel' ? live.channels.get(view.channel) : undefined
    const about = { me, settings: live.settings, channel, policy: view.kind === 'channel' ? live.policyOf(view.channel, view.topic!) : policies.usual }
    const screen = wants('screen', message, about)
    const sound = wants('sound', message, about)
    if ((!screen && !sound) || !await chosen(message.id)) return
    // It can have been read or deleted while this tab waited.
    if (live.me !== me || !unread(message) || looking(message)) return
    if (sound) void ring()
    if (!screen) return
    const sender = message.sender_full_name
    const rest = view.kind === 'channel' ? `${channel?.name}, ${topicName(view.topic!)}` : view.people.length > 1 ? peopleName(view.people.filter((id) => id !== message.sender_id)) : ''
    const hidden = view.kind === 'direct' && live.settings.pm_content_in_desktop_notifications === false
    const key = keyOf(view)
    shown.get(key)?.close()
    const one = show(rest ? `${sender} · ${rest}` : sender, { body: hidden ? t('notifications.newDirect') : textOf(message.content, t('notifications.file')), tag: key, icon: '/icon.svg' },
      () => void router.push(addressOf(view, { near: message.id, name: channel?.name })))
    if (one) shown.set(key, one)
  }
  /** Takes away what was read, moved or deleted. */
  function tidy() {
    for (const [key, one] of shown) {
      if (live.unread.places.has(key)) continue
      one.close()
      shown.delete(key)
    }
  }
  live.listen({
    event(event) {
      if (event.type === 'message') void tell({ ...(event.message as Message), flags: event.flags as string[] })
      else if (shown.size) tidy()
    },
    restarted: tidy,
  })
  watch(() => live.me, () => {
    for (const one of shown.values()) one.close()
    shown.clear()
  })
}
