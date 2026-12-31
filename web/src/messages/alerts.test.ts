import { expect, it } from 'vitest'
import { markWords } from './alerts'

const marked = (html: string, ...words: string[]) => {
  const root = document.createElement('div')
  root.innerHTML = html
  markWords(root, words)
  return root.innerHTML.replaceAll('<mark class="alert-word">', '[').replaceAll('</mark>', ']')
}

it.each([
  ['<p>Lunch, (lunch) or brunch?</p>', ['lunch'], '<p>[Lunch], ([lunch]) or brunch?</p>'],
  ['<p>We use C++. a.b axb</p>', ['c++', 'a.b'], '<p>We use [C++]. [a.b] axb</p>'],
  ['<p><a href="/lunch">my lunch</a> <strong>lunch</strong></p>', ['lunch'], '<p><a href="/lunch">my [lunch]</a> <strong>[lunch]</strong></p>'],
  ['<p>https://example.com/lunch &lt;b&gt;</p>', ['lunch', '<b>'], '<p>https://example.com/lunch [&lt;b&gt;]</p>'],
  ['<p>lunch break</p>', ['lunch', 'lunch break'], '<p>[lunch break]</p>'],
  ['<p>今日の昼食は</p>', ['昼食'], '<p>今日の[昼食]は</p>'],
  ['<p>lunch</p>', [], '<p>lunch</p>'],
])('marks %s', (html, words, want) => {
  expect(marked(html, ...words)).toBe(want)
})

it('follows a list that changes', () => {
  const root = document.createElement('div')
  root.innerHTML = '<p>tea and cake</p>'
  markWords(root, ['tea'])
  markWords(root, ['tea and'])
  expect(root.querySelector('mark')!.textContent).toBe('tea and')
  markWords(root, [])
  expect(root.innerHTML).toBe('<p>tea and cake</p>')
})
