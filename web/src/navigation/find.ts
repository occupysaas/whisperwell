export interface Found { key: string; name: string; /** The newest message there, if known. */ last: number }

const plain = (text: string) => text.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase()
const wordsOf = (text: string) => plain(text).split(/[^\p{L}\p{N}]+/u).filter(Boolean)
// These are written without spaces, so a word can begin anywhere.
const unspaced = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Thai}]/u

/** Those whose words begin with the words of the text. The best come first. */
export function find<T extends Found>(all: readonly T[], text: string, most = 20): T[] {
  const wanted = wordsOf(text)
  if (!wanted.length && text.trim()) return []
  const start = plain(text.trim())
  return all
    .map((one) => ({ one, name: plain(one.name), words: wordsOf(one.name) }))
    .filter(({ name, words }) => wanted.every((w) => words.some((word) => word.startsWith(w)) || (unspaced.test(w) && name.includes(w))))
    .map((f) => ({ ...f, first: start !== '' && f.name.startsWith(start) }))
    .sort((a, b) => Number(b.first) - Number(a.first) || b.one.last - a.one.last || a.name.localeCompare(b.name))
    .slice(0, most).map((f) => f.one)
}
