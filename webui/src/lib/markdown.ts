import { Marked, type Tokens } from 'marked'

export interface MarkdownMediaEntry {
  src: string
  alt?: string
  mime?: string
}

function escapeHTML(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function safeHref(raw: string | null | undefined): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (/^(https?:|mailto:|file:)/i.test(trimmed)) return trimmed
  if (trimmed.startsWith('/') || trimmed.startsWith('#')) return trimmed
  return null
}

function safeInlineImageSrc(raw: string | null | undefined): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (/^data:image\/(png|jpe?g|webp|gif|bmp|avif);base64,[A-Za-z0-9+/=\s]+$/i.test(trimmed)) {
    return trimmed
  }
  return null
}

function lookupMedia(
  mediaMap: Record<string, MarkdownMediaEntry> | undefined,
  href: string | null | undefined,
): MarkdownMediaEntry | null {
  if (!mediaMap || !href) return null
  const trimmed = href.trim()
  if (trimmed in mediaMap) return mediaMap[trimmed]
  try {
    const decoded = decodeURI(trimmed)
    if (decoded in mediaMap) return mediaMap[decoded]
  } catch {
    /* ignore malformed percent-encoding */
  }
  try {
    const decodedComp = decodeURIComponent(trimmed)
    if (decodedComp in mediaMap) return mediaMap[decodedComp]
  } catch {
    /* ignore malformed percent-encoding */
  }
  return null
}

// Active media map scoped to one synchronous marked.parse call.
let activeMediaMap: Record<string, MarkdownMediaEntry> | undefined

const marked = new Marked({
  gfm: true,
  breaks: true,
  renderer: {
    // Raw HTML inside agent transcripts is escaped rather than injected as live DOM.
    html({ text }: Tokens.HTML | Tokens.Tag) {
      return escapeHTML(text)
    },
    link({ href, title, tokens }: Tokens.Link) {
      const text = this.parser.parseInline(tokens)
      const media = lookupMedia(activeMediaMap, href)
      if (media) {
        const titleAttr = ` title="${escapeHTML(title || href || '')}"`
        const altAttr = media.alt ? ` data-media-alt="${escapeHTML(media.alt)}"` : ''
        const mimeAttr = media.mime ? ` data-media-mime="${escapeHTML(media.mime)}"` : ''
        return `<a class="md-media-link" href="${escapeHTML(media.src)}" data-media-src="${escapeHTML(media.src)}"${altAttr}${mimeAttr}${titleAttr}>${text}</a>`
      }
      const safe = safeHref(href)
      if (!safe) return text
      const titleAttr = title ? ` title="${escapeHTML(title)}"` : ''
      return `<a href="${escapeHTML(safe)}"${titleAttr} target="_blank" rel="noopener noreferrer">${text}</a>`
    },
    image({ href, text }: Tokens.Image) {
      const safeSrc = safeInlineImageSrc(href)
      if (safeSrc) {
        const alt = escapeHTML(text || '')
        return `<img class="md-inline-img" src="${escapeHTML(safeSrc)}" alt="${alt}" loading="lazy" />`
      }
      const media = lookupMedia(activeMediaMap, href)
      if (media) {
        const alt = escapeHTML(text || media.alt || '')
        const mimeAttr = media.mime ? ` data-media-mime="${escapeHTML(media.mime)}"` : ''
        return `<img class="md-inline-img" src="${escapeHTML(media.src)}" alt="${alt}"${mimeAttr} loading="lazy" />`
      }
      return escapeHTML(text || href || '[image]')
    },
  },
})

/** Renders Markdown safely to HTML for transcript display (offline, no raw HTML execution). */
export function renderMarkdown(source: string, mediaMap?: Record<string, MarkdownMediaEntry>): string {
  if (!source) return ''
  activeMediaMap = mediaMap
  try {
    return String(marked.parse(source))
  } finally {
    activeMediaMap = undefined
  }
}
