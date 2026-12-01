import { Marked, type Tokens } from 'marked'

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
      return escapeHTML(text || href || '[image]')
    },
  },
})

/** Renders Markdown safely to HTML for transcript display (offline, no raw HTML execution). */
export function renderMarkdown(source: string): string {
  if (!source) return ''
  return String(marked.parse(source))
}
