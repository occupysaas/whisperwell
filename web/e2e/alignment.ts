import type { Page } from '@playwright/test'

/** Take one snapshot so loading another row can't move a box between reads. */
export async function misaligned(page: Page) {
  return page.evaluate(() => {
    const groups = new Map<Element, { name: string; rect: DOMRect }[]>()
    const problems: string[] = []
    const controls = 'input, select, button, a[data-button]'
    for (const el of document.querySelectorAll<HTMLElement>(controls)) {
      if (!el.checkVisibility({ visibilityProperty: true })) continue
      const style = getComputedStyle(el)
      if (style.position === 'fixed' || style.position === 'absolute') continue
      if (el.matches('button') && !parseFloat(style.borderTopWidth)) continue
      const target = el.matches('[type=checkbox], [type=radio]') ? el.closest('label') ?? el : el
      const rect = target.getBoundingClientRect()
      if (!rect.width || !rect.height) continue

      // A form row crosses field wrappers. Elsewhere only compare siblings,
      // except for the shell's nested menus and the boxed sort headings.
      const group = target.closest('[data-form-row], header, [data-sort-row]')
        ?? target.closest('[role=toolbar], footer')
        ?? (el.matches('[aria-haspopup=menu]') ? target.parentElement!.parentElement : null)
        ?? target.parentElement!
      const peers = groups.get(group) ?? []
      const label = el.getAttribute('aria-label') ?? (el instanceof HTMLInputElement || el instanceof HTMLSelectElement
        ? el.labels?.[0]?.innerText ?? el.id : el.innerText)
      const name = `${el.localName} ${label.trim().slice(0, 60)} (top ${rect.top}, height ${rect.height})`
      for (const peer of peers) {
        const other = peer.rect
        if (rect.bottom <= other.top || rect.top >= other.bottom) continue
        if (Math.abs(rect.top - other.top) > 1 || Math.abs(rect.height - other.height) > 1) {
          problems.push(`${group.localName}: ${peer.name} and ${name} are out of line`)
        }
      }
      peers.push({ name, rect })
      groups.set(group, peers)
    }
    return problems
  })
}
