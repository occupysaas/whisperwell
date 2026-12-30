import type { ComputedRef, InjectionKey } from 'vue'

/** What FormField tells the control inside it, so labels and messages always connect. */
export interface FieldContext {
  id: string
  /** For controls that a label element can't name, such as the text editor. */
  label: ComputedRef<string>
  describedBy: ComputedRef<string | undefined>
  invalid: ComputedRef<boolean>
}
export const fieldKey: InjectionKey<FieldContext | undefined> = Symbol('field')

/** One height and border for every input, select and button. */
export const controlClass = 'block h-11 w-full rounded border bg-bg px-3 text-ink disabled:cursor-not-allowed disabled:bg-tag disabled:text-muted'
