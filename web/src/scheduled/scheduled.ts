import type { View } from '../messages/addresses'
import { others } from '../messages/addresses'

/** A message that waits for its time, as the server tells of it. */
export interface RawScheduled { scheduled_message_id: number; type: string; to: number | number[]; topic?: string; content: string; rendered_content: string; scheduled_delivery_timestamp: number; failed: boolean }
export interface Scheduled { id: number; view: View; text: string; html: string; /** In seconds. */ at: number; failed: boolean }

export const scheduledOf = (m: RawScheduled, me: number): Scheduled => ({
  id: m.scheduled_message_id, text: m.content, html: m.rendered_content, at: m.scheduled_delivery_timestamp, failed: m.failed,
  view: typeof m.to === 'number' ? { kind: 'channel', channel: m.to, topic: m.topic ?? '' } : { kind: 'direct', people: others(m.to, me) },
})
export interface RawReminder { reminder_id: number; reminder_target_message_id: number; rendered_content: string; scheduled_delivery_timestamp: number }
/** What someone wants to be reminded of. `html` is what the server's bot will say. */
export interface Reminder { id: number; message: number; html: string; /** In seconds. */ at: number }
export const reminderOf = (r: RawReminder): Reminder => ({ id: r.reminder_id, message: r.reminder_target_message_id, html: r.rendered_content, at: r.scheduled_delivery_timestamp })
export const inOrder = <T extends { id: number; at: number }>(list: T[]) => [...list].sort((a, b) => a.at - b.at || a.id - b.id)

/** Times that people often want: this evening, tomorrow morning and Monday morning. In seconds. */
export function usualTimes(now = new Date()) {
  const at = (days: number, hour: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, hour).getTime() / 1000
  const monday = (8 - now.getDay()) % 7 || 7
  return [...(now.getHours() < 17 ? [at(0, 18)] : []), at(1, 9), ...(monday > 1 ? [at(monday, 9)] : [])]
}

const two = (n: number) => String(n).padStart(2, '0')
/** What the fields for a date and a time hold, where the reader is. */
export function fieldsOf(seconds: number) {
  const d = new Date(seconds * 1000)
  return { date: `${String(d.getFullYear()).padStart(4, '0')}-${two(d.getMonth() + 1)}-${two(d.getDate())}`, time: `${two(d.getHours())}:${two(d.getMinutes())}` }
}
/** The seconds that the fields mean, or nothing if one is empty. */
export function secondsOf(date: string, time: string) {
  const at = new Date(`${date}T${time}`).getTime() / 1000
  return Number.isNaN(at) ? undefined : at
}
