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

  it('rewrites verified local session image links and inline images via mediaMap', () => {
    const html = renderMarkdown(
      '[六张实机抓帧对照](work/evidence/verified-six.png)\n\n![内联图](<work/evidence/my shot.jpg>)',
      {
        'work/evidence/verified-six.png': {
          src: '/api/sessions/media?harness=pi&session_id=s1&media_id=md-1111',
          alt: '六张实机抓帧对照',
          mime: 'image/png',
        },
        'work/evidence/my shot.jpg': {
          src: '/api/sessions/media?harness=pi&session_id=s1&media_id=md-2222',
          alt: '内联图',
          mime: 'image/jpeg',
        },
      },
    )
    expect(html).toContain('class="md-media-link"')
    expect(html).toContain('data-media-src="/api/sessions/media?harness=pi&amp;session_id=s1&amp;media_id=md-1111"')
    expect(html).toContain('<img class="md-inline-img" src="/api/sessions/media?harness=pi&amp;session_id=s1&amp;media_id=md-2222" alt="内联图"')
  })
})
