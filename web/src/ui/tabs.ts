import { computed, provide, useId, type ComputedRef, type InjectionKey, type Ref, type WritableComputedRef } from 'vue'

/** `error` says that a field in the tab has an error. */
export interface Tab { key: string; label: string; error?: boolean }
export interface TabsContext { id: string; tabs: ComputedRef<readonly Tab[]>; active: WritableComputedRef<string> }
export const tabsKey: InjectionKey<TabsContext> = Symbol('tabs')

/** Connects one TabList with its TabPanels below. Without a valid choice, the
 * first tab is active. */
export function useTabs(tabs: () => readonly Tab[], selected: Ref<string>) {
  const active = computed({
    get: () => (tabs().some(tab => tab.key === selected.value) ? selected.value : tabs()[0]?.key ?? ''),
    set: key => (selected.value = key),
  })
  const context: TabsContext = { id: useId(), tabs: computed(tabs), active }
  provide(tabsKey, context)
  return context
}
