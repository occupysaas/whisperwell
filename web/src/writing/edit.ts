/** A change of a text: what goes where, and what is selected afterwards. */
export interface Edit { from: number; to: number; text: string; start: number; end: number }

/** Puts a mark on both sides of what is selected, or takes it away. */
export function wrap(text: string, start: number, end: number, mark: string): Edit {
  while (start < end && /\s/.test(text[start]!)) start++
  while (end > start && /\s/.test(text[end - 1]!)) end--
  const n = mark.length
  const inside = text.slice(start, end)
  // One * beside another is half of **, and three are both.
  const stars = (from: string, back: boolean) => (back ? /\**$/ : /^\**/).exec(from)![0].length
  const has = (before: string, after: string) => {
    if (!before.endsWith(mark) || !after.startsWith(mark)) return false
    return mark[0] !== '*' || [stars(before, true), stars(after, false)].every((count) => count === n || count === 3)
  }
  if (start !== end && has(text.slice(0, start), text.slice(end))) return { from: start - n, to: end + n, text: inside, start: start - n, end: end - n }
  if (inside.length > 2 * n && has(inside.slice(0, stars(inside, false) || n), inside.slice(-(stars(inside, true) || n)))) {
    return { from: start, to: end, text: inside.slice(n, -n), start, end: end - 2 * n }
  }
  return { from: start, to: end, text: mark + inside + mark, start: start + n, end: end + n }
}

/** Begins every selected line with a mark, or takes it away if all have it. */
export function lines(text: string, start: number, end: number, mark: string): Edit {
  const from = text.lastIndexOf('\n', start - 1) + 1
  const next = text.indexOf('\n', end)
  const to = next < 0 ? text.length : next
  const all = text.slice(from, to).split('\n')
  const off = all.every((line) => line.startsWith(mark))
  const changed = all.map((line) => (off ? line.slice(mark.length) : mark + line)).join('\n')
  const stop = from + changed.length
  return { from, to, text: changed, start: start === end ? stop : from, end: stop }
}

/** A fence longer than any in the text. The formatter leaves out two characters, and a fence can hide behind them. */
export const fenceFor = (text: string) => '`'.repeat(Math.max(3, ...[...text.replaceAll('\u0002', '').replaceAll('\u0003', '').matchAll(/^ {0,3}(`{3,})/gm)].map((m) => m[1]!.length + 1)))

export function code(text: string, start: number, end: number): Edit {
  const inside = text.slice(start, end)
  if (!inside.includes('\n')) return wrap(text, start, end, '`')
  const fence = fenceFor(inside)
  const before = start > 0 && text[start - 1] !== '\n' ? '\n' : ''
  const after = end < text.length && text[end] !== '\n' ? '\n' : ''
  const at = start + before.length + fence.length + 1
  return { from: start, to: end, text: `${before}${fence}\n${inside}\n${fence}${after}`, start: at, end: at + inside.length }
}

/** With an address selected, the text of the link is still missing. Otherwise the address is. */
export function link(text: string, start: number, end: number): Edit {
  const inside = text.slice(start, end)
  if (/^https?:\/\/\S+$/.test(inside)) return { from: start, to: end, text: `[](${inside})`, start: start + 1, end: start + 1 }
  const address = 'https://'
  const at = start + inside.length + 3
  return { from: start, to: end, text: `[${inside}](${address})`, start: at, end: at + address.length }
}

/** Puts text in as a paragraph of its own. */
export function paragraph(text: string, start: number, end: number, more: string): Edit {
  const before = text.slice(0, start).trimEnd() ? (text.slice(0, start).endsWith('\n') ? '' : '\n') : ''
  const at = start + before.length + more.length
  return { from: start, to: end, text: before + more, start: at, end: at }
}

/** Whether a place in the text is in a block of code that is still open there. */
export function inFence(text: string, at: number) {
  let open: string | undefined
  for (const line of text.slice(0, at).split('\n')) {
    const fence = /^ {0,3}(`{3,}|~{3,})/.exec(line)?.[1]
    if (!fence) continue
    if (open === undefined) open = fence
    else if (fence[0] === open[0] && fence.length >= open.length && line.trim() === fence) open = undefined
  }
  return open !== undefined
}

/** What the server would make of the text at its ends. */
export const tidy = (text: string) => text.trimEnd().replace(/^\n+/, '')
