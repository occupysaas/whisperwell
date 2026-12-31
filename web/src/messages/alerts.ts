// Adapted from Zulip: web/src/alert_words.ts, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the page's text is marked instead of its HTML, also in languages
// that write without spaces.

// The server's `alert_pattern` has the same rule.
const joined = '\\u0e00-\\u0e7f\\u3040-\\u30ff\\u3400-\\u9fff\\uac00-\\ud7af'
const wide = '\\u3000-\\u303f\\uff00-\\uff20'
const starts = new RegExp(`^[${joined}]`)
const ends = new RegExp(`[${joined}]$`)

function pattern(words: readonly string[]) {
  // The longest first, so that it wins over one that it begins with.
  const all = [...words].sort((a, b) => b.length - a.length).map((word) =>
    `${starts.test(word) ? '' : `(?<=^|[\\s(".,';\\[*\`>${wide}])`}${word.replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&')}${ends.test(word) ? '' : `(?=$|[\\s)"?:.,';\\]!*\`${wide}])`}`)
  return new RegExp(all.join('|'), 'giu')
}

/** Where a selection's end is, counted in letters from the beginning of an element. */
function letters(root: HTMLElement, node: Node | null, offset: number) {
  if (!node || !root.contains(node)) return
  const range = document.createRange()
  range.setStart(root, 0)
  range.setEnd(node, offset)
  return range.toString().length
}

function place(root: HTMLElement, count: number): [Node, number] {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  let last: Text | undefined
  while (walker.nextNode()) {
    last = walker.currentNode as Text
    if (count <= last.length) return [last, count]
    count -= last.length
  }
  return last ? [last, last.length] : [root, 0]
}

/** Marks these words below an element, and takes away the marks of before. */
export function markWords(root: HTMLElement, words: readonly string[]) {
  const before = root.querySelectorAll('.alert-word')
  if (!before.length && !words.length) return
  // What someone selected stays selected.
  const selected = getSelection()
  const { anchorNode = null, anchorOffset = 0, focusNode = null, focusOffset = 0 } = selected && !selected.isCollapsed ? selected : {}
  const anchor = letters(root, anchorNode, anchorOffset)
  const focus = letters(root, focusNode, focusOffset)
  change(root, before, words)
  if (anchor === undefined && focus === undefined) return
  const [from, start] = anchor === undefined ? [anchorNode!, anchorOffset] : place(root, anchor)
  const [to, end] = focus === undefined ? [focusNode!, focusOffset] : place(root, focus)
  selected!.setBaseAndExtent(from, start, to, end)
}

function change(root: HTMLElement, before: NodeListOf<Element>, words: readonly string[]) {
  for (const mark of before) mark.replaceWith(...mark.childNodes)
  if (before.length) root.normalize()
  if (!words.length) return
  const find = pattern(words)
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const texts: Text[] = []
  // A mark can't stand in a formula.
  while (walker.nextNode()) if (!walker.currentNode.parentElement?.closest('math')) texts.push(walker.currentNode as Text)
  for (const text of texts) {
    // From the end, so that the places before stay right.
    for (const { 0: word, index } of [...text.data.matchAll(find)].reverse()) {
      const mark = document.createElement('mark')
      mark.className = 'alert-word'
      const found = text.splitText(index)
      found.splitText(word.length)
      found.replaceWith(mark)
      mark.append(found)
    }
  }
}
