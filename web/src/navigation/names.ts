import { useI18n } from 'vue-i18n'
import { sameText } from '../i18n'
import { useLiveStore } from '../live/live'
import type { View } from '../messages/addresses'
import { addressOf } from '../messages/addresses'

/** Names and addresses of channels, topics and conversations. */
export function useNames() {
  const { t, locale } = useI18n()
  const live = useLiveStore()
  const topicName = (topic: string) => topic || t('messages.noTopic')
  /** The topic that someone means. The name of the one without a name is ours. */
  const topicMeant = (text: string) => ([t('messages.noTopic'), 'general chat', '(no topic)'].some((name) => sameText(name, text.trim())) ? '' : text.trim())
  const peopleName = (ids: number[]) => (ids.join() === String(live.me)
    ? t('messages.withYourself')
    : new Intl.ListFormat(locale.value).format(ids.map((id) => live.people.get(id) || t('messages.unknown'))))
  const address = (view: View) => addressOf(view, { name: view.kind === 'channel' ? live.channels.get(view.channel)?.name : undefined })
  return { topicName, topicMeant, peopleName, address }
}
