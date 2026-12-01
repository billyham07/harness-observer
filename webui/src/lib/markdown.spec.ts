import { describe, expect, it } from 'vitest'
import { renderMarkdown } from './markdown'

describe('renderMarkdown', () => {
  it('renders headings, lists and fenced code blocks', () => {
    const html = renderMarkdown('### Plan\n\n- step 1\n\n```ts\nconst x = 1\n```')
    expect(html).toContain('<h3>Plan</h3>')
    expect(html).toContain('<li>step 1</li>')
    expect(html).toContain('<pre><code')
    expect(html).toContain('const x = 1')
  })

  it('escapes raw HTML and strips unsafe javascript: links', () => {
    const html = renderMarkdown(
      '<script>alert(1)</script>\n\n[click](javascript:alert(2)) [ok](https://example.com)',
    )
    expect(html).not.toContain('<script>')
    expect(html).toContain('&lt;script&gt;')
    expect(html).not.toContain('javascript:')
    expect(html).toContain('click')
    expect(html).toContain('href="https://example.com"')
  })

  it('renders safe inline data:image URIs while keeping external or svg images escaped', () => {
    const html = renderMarkdown(
      '![ok](data:image/png;base64,iVBORw0KGgo=) ![ext](https://example.com/a.png) ![bad](data:image/svg+xml;base64,PHN2Zz4=)',
    )
    expect(html).toContain('<img class="md-inline-img" src="data:image/png;base64,iVBORw0KGgo=" alt="ok"')
    expect(html).not.toContain('src="https://example.com/a.png"')
    expect(html).not.toContain('image/svg+xml')
  })
})
