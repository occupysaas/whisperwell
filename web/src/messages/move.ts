import type { LiveEvent } from '../live/queue'

export function moveOf(event: LiveEvent) {
  if (event.type !== 'update_message' || typeof event.orig_subject !== 'string') return
  const from = event.stream_id as number
  const channel = (event.new_stream_id as number | undefined) ?? from
  const old = event.orig_subject
  const topic = (event.subject as string | undefined) ?? old
  // The server shortens a name to 60 characters after adding the mark.
  const resolved = '✔ ' + ([...old].length > 58 ? [...old].slice(0, 55).join('') + '...' : old)
  const resolution = channel === from && (old.startsWith('✔ ') ? !topic.startsWith('✔ ') && old === '✔ ' + topic : topic === resolved)
  return { from, old, channel, topic, ids: event.message_ids as number[], all: event.propagate_mode === 'change_all',
    time: resolution ? undefined : event.edit_timestamp as number }
}
