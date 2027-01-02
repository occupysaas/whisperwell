import { ref } from 'vue'
import type { Schemas } from '../api/client'
import type { View } from './addresses'
import type { Part } from './parts'
import { windowKey } from './parts'

// What programs for Slack show to one person: forms, and messages that nobody else sees.
// Neither is kept. After loading the page again they are gone.
export type Form = Omit<Schemas['SlackView'], 'parts'> & { parts: Part[] }
export interface Note { id: number; bot: number; channel: number | null; people: number[] | null; topic: string | null; html: string }

/** The open forms. The last one is on top. */
export const forms = ref<Form[]>([])
export const notes = ref<Note[]>([])

export function showForm(form: Form) {
  forms.value = forms.value.some((f) => f.id === form.id) ? forms.value.map((f) => (f.id === form.id ? form : f)) : [...forms.value, form]
}

export function hearPrograms(event: Record<string, unknown>) {
  if (event.op === 'note') notes.value = [...notes.value.filter((n) => n.id !== (event.note as Note).id), event.note as Note].slice(-20)
  else if (event.op === 'view' && event.window === windowKey) showForm(event.view as Form)
}

export function forgetPrograms() {
  forms.value = []
  notes.value = []
}

/** The messages for one person that belong to what is open. */
export const notesIn = (view: View, me: number) => notes.value.filter((n) => view.kind === 'channel'
  ? n.channel === view.channel && (view.topic === undefined || (n.topic ?? '').toLowerCase() === view.topic.toLowerCase())
  : !!n.people && String(n.people.filter((id) => id !== me).sort((a, b) => a - b)) === String(view.people.filter((id) => id !== me).sort((a, b) => a - b)))
