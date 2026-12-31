import type { View } from '../messages/addresses'

/** A topic or conversation, and what is unread there. */
export interface Unread { key: string; view: View; ids: Set<number>; newest: number }

export const keyOf = (view: View) => (view.kind === 'direct' ? `d${view.people.join()}` : `c${view.channel} ${view.topic!.toLowerCase()}`)

/** The numbers of all unread messages, by topic and conversation. */
export class UnreadMessages {
  private where = new Map<number, Unread>()
  readonly places = new Map<string, Unread>()

  get size() {
    return this.where.size
  }

  add(id: number, view: View) {
    if (this.where.has(id)) return
    const key = keyOf(view)
    let place = this.places.get(key)
    if (!place) this.places.set(key, place = { key, view, ids: new Set(), newest: 0 })
    if (id > place.newest) {
      place.newest = id
      place.view = view // the topic as it was written last
    }
    place.ids.add(id)
    this.where.set(id, place)
  }

  move(ids: number[], destination?: View) {
    const unread = ids.filter((id) => this.where.has(id))
    this.remove(unread)
    if (destination) for (const id of unread) this.add(id, destination)
  }

  remove(ids: Iterable<number>) {
    for (const id of ids) {
      const place = this.where.get(id)
      if (!place) continue
      this.where.delete(id)
      place.ids.delete(id)
      if (!place.ids.size) this.places.delete(place.key)
      else if (id === place.newest) place.newest = [...place.ids].reduce((a, b) => Math.max(a, b))
    }
  }

  /** For someone who left a channel. */
  leave(channel: number) {
    for (const place of [...this.places.values()]) {
      if (place.view.kind === 'channel' && place.view.channel === channel) this.remove([...place.ids])
    }
  }

  clear() {
    this.where.clear()
    this.places.clear()
  }
}
