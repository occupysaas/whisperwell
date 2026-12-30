import { computed, hasInjectionContext, inject, onScopeDispose, provide, shallowReactive, type InjectionKey } from 'vue'

const checks = new Set<() => boolean>()
const within: InjectionKey<Set<() => boolean>> = Symbol('unsaved')

/** Asks before the page is left while `check` says there are unsaved changes. */
export function useUnsaved(check: () => boolean) {
  const inside = hasInjectionContext() ? inject(within, undefined) : undefined
  checks.add(check)
  inside?.add(check)
  onScopeDispose(() => {
    checks.delete(check)
    inside?.delete(check)
  })
}
/** Whether anything inside this component has unsaved changes. */
export function useUnsavedInside() {
  const inside = shallowReactive(new Set<() => boolean>())
  provide(within, inside)
  return computed(() => [...inside].some((check) => check()))
}
export const hasUnsaved = () => [...checks].some((check) => check())
