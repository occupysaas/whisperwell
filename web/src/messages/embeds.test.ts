import { expect, test } from 'vitest'
import { forPage } from './embeds'

const embed = (picture: string) => `<p>x</p><div class="message_embed"><a style="background-image: url(&quot;${picture}&quot;)" href="https://example.com/?a&amp;b=&#34;" class="message_embed_image"></a><div class="data-container"><div class="message_embed_title"><a href="https://example.com/" title="T">T</a></div><div class="message_embed_description">D</div></div></div>`

test('shows the picture of a linked page without a style', () => {
  const html = forPage(embed('/external_content/abc'))
  expect(html).not.toContain('style=')
  const page = new DOMParser().parseFromString(html, 'text/html')
  const link = page.querySelector<HTMLAnchorElement>('.message_embed_image')!
  expect(link.getAttribute('href')).toBe('https://example.com/?a&b="')
  expect(link.querySelector('img')!.getAttribute('src')).toBe('/external_content/abc')
  expect(page.querySelector('.message_embed_title')!.getAttribute('dir')).toBe('auto')
})

test('leaves out a picture that there is not', () => {
  const html = forPage(embed('/external_content/none'))
  expect(html).not.toContain('message_embed_image')
  expect(html).not.toContain('style=')
  expect(html).toContain('message_embed_description')
})

test('leaves other messages alone', () => {
  expect(forPage('<p>&lt;a style="background-image"&gt;</p>')).toBe('<p>&lt;a style="background-image"&gt;</p>')
})
