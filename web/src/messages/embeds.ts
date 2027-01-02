/** The address of the picture of a page that has none. */
const none = '/external_content/none'
const image = /<a style="background-image: url\(&quot;([^"]*?)&quot;\)" href="([^"]*)" class="message_embed_image"><\/a>/g

/**
 * The HTML of a message as our page shows it. The server writes the picture of a linked page as
 * a style, as Zulip does, which our page rules forbid. Its link says nothing that the title
 * doesn't say, so that only the title can be reached with the keyboard.
 */
export const forPage = (html: string) => html
  .replace(image, (_, picture: string, address: string) => picture === none ? '' : `<a href="${address}" class="message_embed_image" tabindex="-1" aria-hidden="true"><img src="${picture}" alt=""></a>`)
  .replace(/<div class="message_embed_(title|description)">/g, '<div class="message_embed_$1" dir="auto">')
  .replaceAll('<img ', '<img loading="lazy" ')
