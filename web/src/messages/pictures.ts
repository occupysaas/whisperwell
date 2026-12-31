import { shallowRef } from 'vue'

export interface Picture { address: string; preview: string; name: string; width: number; height: number }

/** The picture that is shown large. The page has one dialog for it. */
export const picture = shallowRef<Picture>()

/** A picture is this large in a message, at most. */
const most = { width: 352, height: 256 }

function read(img: HTMLImageElement, link: HTMLAnchorElement): Picture {
  const [width = 0, height = 0] = (img.dataset.originalDimensions ?? '').split('x').map(Number)
  let name = link.pathname.split('/').pop()!
  try { name = decodeURIComponent(name) } catch { /* as it's written */ }
  return { address: link.getAttribute('href')!, preview: img.getAttribute('src')!, name: link.getAttribute('aria-label') || link.title || img.alt || name, width, height }
}

/** The picture that was clicked, if it was one. */
export function pictureAt(target: Element): Picture | undefined {
  const link = target.closest<HTMLAnchorElement>('a.picture')
  const img = link?.querySelector('img')
  return link && img ? read(img, link) : undefined
}

/** Gives pictures their room before they load, a name, and a link that opens them. */
export function preparePictures(root: HTMLElement) {
  for (const img of root.querySelectorAll<HTMLImageElement>(':is(.message_inline_image img, img.inline-image)')) {
    let link = img.closest('a')
    if (!link) {
      link = document.createElement('a')
      link.href = img.dataset.originalSrc ?? ''
      img.replaceWith(link)
      link.append(img)
    } else if (img.matches('.inline-image') && link.getAttribute('href') !== img.dataset.originalSrc) continue // it leads elsewhere
    link.classList.add('picture')
    const { name, width, height } = read(img, link)
    // The link has the name. Hearing it twice helps nobody.
    img.alt = ''
    img.loading = 'lazy'
    link.setAttribute('aria-label', name)
    if (width > 0 && height > 0) {
      img.style.width = `${Math.max(1, Math.round(Math.min(width, most.width, most.height * width / height)))}px`
      img.style.aspectRatio = `${width} / ${height}`
    }
    // Someone may have deleted the file.
    img.onerror = () => link.classList.add('missing')
  }
}
