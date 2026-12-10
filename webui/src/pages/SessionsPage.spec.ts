import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { defineComponent, h } from 'vue'
import type { LogPage, SessionPage, SessionRow, SessionTranscript } from '@/api/types'
import { setLang } from '@/i18n'
import { resumeCommand } from '@/lib/resume'
import {
  installQueryState,
  resetFilters,
  setSelection,
  setSessionsPage,
  setSessionsSearch,
  state,
} from '@/composables/useQueryState'
import SessionsPage from './SessionsPage.vue'

const Blank = defineComponent({ render: () => h('div') })

const sessionRow = (over: Partial<SessionRow> = {}): SessionRow => ({
  harness: 'antigravity-cli',
  session_id: '4652ff8b-d2fb-403f-977b-bbf477b5cdae',
  session_title: '核实Antigravity自定义agents.md配额消耗',
  client: 'Antigravity CLI',
  provider: 'google',
  model: 'gemini-4-neon',
  reasoning_effort: 'high',
  project: 'harness-observer',
  cwd: 'C:\\Users\\root\\Documents\\harness-observer',
  git_branch: 'main',
  source_file: 'C:\\Users\\root\\.gemini\\antigravity-cli\\conversations\\4652ff8b.db',
  first_seen: '2026-11-30T07:00:00Z',
  last_seen: '2026-11-30T07:44:13Z',
  turns: 9,
  input_tokens: 15000,
  cache_read_tokens: 120000,
  cache_write_tokens: 0,
  prompt_tokens: 135000,
  output_tokens: 4500,
  reasoning_tokens: 1800,
  observed_tokens: 139500,
  tool_calls: 12,
  tool_errors: 0,
  tool_error_evidence: 'observed',
  reported_cost_usd: null,
  estimated_api_cost_usd: 0.42,
  pricing_coverage_ratio: 1,
  ...over,
})

const page: SessionPage = {
  rows: [
    sessionRow(),
    sessionRow({
      harness: 'pi',
      session_id: '01a22a26-e9b6-7777-807c-7f47b16eb442',
      session_title: 'MuMu安装并提取代理APK',
      cwd: 'C:\\Users\\root',
      project: 'root',
      git_branch: null,
    }),
  ],
  harness_counts: [
    { harness: 'antigravity-cli', sessions: 1 },
    { harness: 'pi', sessions: 1 },
  ],
  page: 1,
  page_size: 50,
  total: 2,
  pages: 1,
  has_more: false,
  sort: 'recent',
  order: 'desc',
  pricing_available: true,
}

const emptyTurns: LogPage = {
  rows: [],
  page: 1,
  page_size: 100,
  total: 0,
  pages: 0,
  has_more: false,
  sort: 'time',
  order: 'asc',
  pricing_available: true,
}

const sampleTranscript: SessionTranscript = {
  harness: 'antigravity-cli',
  session_id: '4652ff8b-d2fb-403f-977b-bbf477b5cdae',
  source_file: 'C:\\Users\\root\\.gemini\\antigravity-cli\\conversations\\4652ff8b.db',
  format: 'antigravity-sqlite',
  available: true,
  total_messages: 2,
  messages: [
    {
      id: 'step-0',
      role: 'user',
      blocks: [
        { type: 'text', text: 'Check quota usage' },
        { type: 'image', image: { id: 'step-0-u-0', mime_type: 'image/png', alt: 'quota.png' } },
      ],
    },
    {
      id: 'step-1',
      role: 'assistant',
      model: 'gemini-4-neon',
      blocks: [
        { type: 'thinking', text: 'Inspecting local steps' },
        {
          type: 'tool_call',
          tool_call_id: 'c1',
          tool_name: 'read_file',
          tool_input: '{"path":"AGENTS.md"}',
          tool_output: '# AGENTS',
          tool_images: [{ id: 'step-2-t-0', mime_type: 'image/png', alt: 'capture.png' }],
        },
        {
          type: 'text',
          text: 'Quota looks normal.\n\n[六张实机抓帧对照](work/evidence/verified-six.png)',
          inline_images: [
            {
              id: 'md-1234abcd',
              mime_type: 'image/png',
              alt: '六张实机抓帧对照',
              href: 'work/evidence/verified-six.png',
            },
          ],
        },
        {
          type: 'image',
          image: { id: 'md-1234abcd', mime_type: 'image/png', alt: '六张实机抓帧对照' },
        },
      ],
    },
  ],
}

let requests: string[] = []

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

async function mountSessions() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: Blank },
      { path: '/sessions', component: SessionsPage },
      { path: '/logs', component: Blank },
    ],
  })
  await router.push('/sessions')
  await router.isReady()
  installQueryState(router)
  const wrapper = mount(SessionsPage, { global: { plugins: [router] } })
  await flushPromises()
  return { wrapper, router }
}

const sessionsRequests = () =>
  requests.filter((r) => r.startsWith('/api/sessions') && !r.startsWith('/api/sessions/transcript'))

describe('sessions page', () => {
  beforeEach(() => {
    setLang('en')
    resetFilters()
    requests = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        requests.push(url)
        if (url.startsWith('/api/sessions/transcript')) return jsonResponse(sampleTranscript)
        if (url.startsWith('/api/sessions')) return jsonResponse(page)
        if (url.startsWith('/api/logs')) return jsonResponse(emptyTurns)
        if (url.startsWith('/api/hierarchy')) return jsonResponse({ levels: [], nodes: [] })
        if (url.startsWith('/api/facets')) return jsonResponse({ facets: [] })
        return jsonResponse({})
      }),
    )
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  it('builds verified CLI resume commands per harness', () => {
    expect(
      resumeCommand({ harness: 'antigravity-cli', session_id: 'abc', cwd: 'C:\\repo' }),
    ).toEqual({
      command: 'agy --conversation abc',
      withDir: 'cd "C:\\repo" && agy --conversation abc',
    })
    expect(resumeCommand({ harness: 'pi', session_id: 's1', cwd: null })?.command).toBe('pi --session s1')
    expect(resumeCommand({ harness: 'omp', session_id: 's2', cwd: null })?.command).toBe('omp --resume=s2')
    expect(resumeCommand({ harness: 'codex-cli', session_id: 's3', cwd: null })?.command).toBe('codex resume s3')
    expect(resumeCommand({ harness: 'claude-code', session_id: 's4', cwd: null })?.command).toBe('claude --resume s4')
    expect(resumeCommand({ harness: 'opencode', session_id: 's5', cwd: null })?.command).toBe('opencode -s s5')
    expect(resumeCommand({ harness: 'antigravity', session_id: 's6', cwd: null })).toBeNull()
  })

  it('groups sessions under workspaces on the left and displays detail on the right', async () => {
    const { wrapper } = await mountSessions()
    expect(sessionsRequests()).toHaveLength(1)
    expect(wrapper.findAll('.ws-group')).toHaveLength(2)
    expect(wrapper.findAll('.session-item')).toHaveLength(2)

    const text = wrapper.text()
    expect(text).toContain('核实Antigravity自定义agents.md配额消耗')
    expect(text).toContain('MuMu安装并提取代理APK')
    expect(text).toContain('C:\\Users\\root\\Documents\\harness-observer')
    // First session auto-opens on the right with its resume command and live conversation transcript.
    expect(text).toContain('agy --conversation 4652ff8b-d2fb-403f-977b-bbf477b5cdae')
    expect(text).toContain('Check quota usage')
    expect(text).toContain('Quota looks normal.')
    expect(text).toContain('read_file')
    expect(text).toContain('1 img')

    // User image renders via the read-only /api/sessions/media endpoint and opens lightbox on click.
    const userImg = wrapper.find('.img-standalone img.img-thumb')
    expect(userImg.exists()).toBe(true)
    expect(userImg.attributes('src')).toContain('/api/sessions/media?')
    expect(userImg.attributes('src')).toContain('media_id=step-0-u-0')

    await wrapper.find('.img-standalone .img-thumb-btn').trigger('click')
    await flushPromises()
    const lightbox = document.body.querySelector('.lightbox-backdrop img.lightbox-img')
    expect(lightbox).toBeTruthy()
    expect(lightbox?.getAttribute('src')).toContain('media_id=step-0-u-0')

    // Expanding the tool call exposes its returned image thumbnail too.
    await wrapper.find('.tool-box .fold-head').trigger('click')
    await flushPromises()
    const toolImg = wrapper.find('.tool-box .media-grid img.img-thumb')
    expect(toolImg.exists()).toBe(true)
    expect(toolImg.attributes('src')).toContain('media_id=step-2-t-0')

    // Clicking a verified local image hyperlink inside Markdown opens the lightbox too.
    const mediaLink = wrapper.find('a.md-media-link')
    expect(mediaLink.exists()).toBe(true)
    await mediaLink.trigger('click')
    await flushPromises()
    const linkedLightbox = document.body.querySelector('.lightbox-backdrop img.lightbox-img')
    expect(linkedLightbox?.getAttribute('src')).toContain('media_id=md-1234abcd')

    wrapper.unmount()
  })

  it('sends search query and page changes to the server', async () => {
    const { wrapper } = await mountSessions()
    setSessionsSearch('MuMu')
    await flushPromises()
    expect(sessionsRequests()[1]).toContain('q=MuMu')

    setSessionsPage(2)
    await flushPromises()
    expect(sessionsRequests()[2]).toContain('page=2')
    wrapper.unmount()
  })

  it('switches selected session in the workspace tree and jumps to session logs', async () => {
    const { wrapper, router } = await mountSessions()
    await wrapper.findAll('.session-item')[1].trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('pi --session 01a22a26-e9b6-7777-807c-7f47b16eb442')

    const logsBtn = wrapper.findAll('.hero-actions button').find((b) => b.text().includes('Open in Logs'))
    expect(logsBtn).toBeTruthy()
    await logsBtn!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/logs')
    expect(router.currentRoute.value.query.session).toBe('01a22a26-e9b6-7777-807c-7f47b16eb442')
    wrapper.unmount()
  })

  it('syncs sidebar harness pills with full server counts, selection, and pagination', async () => {
    const multiPageCounts = [
      { harness: 'antigravity', sessions: 230 },
      { harness: 'pi', sessions: 30 },
      { harness: 'claude-desktop', sessions: 8 },
    ]
    const allPage: SessionPage = {
      rows: [
        sessionRow({ harness: 'antigravity', session_id: 'ag-1' }),
        sessionRow({ harness: 'pi', session_id: 'pi-1', cwd: 'C:\\Users\\root', project: 'root' }),
      ],
      harness_counts: multiPageCounts,
      page: 1,
      page_size: 50,
      total: 268,
      pages: 6,
      has_more: true,
      sort: 'recent',
      order: 'desc',
      pricing_available: true,
    }
    const claudePage: SessionPage = {
      rows: [
        sessionRow({
          harness: 'claude-desktop',
          session_id: 'cd-1',
          session_title: 'Inspect k8s cluster',
          cwd: 'C:\\Users\\root\\Documents\\ai_k8s',
          project: 'ai_k8s',
        }),
      ],
      harness_counts: multiPageCounts,
      page: 1,
      page_size: 50,
      total: 8,
      pages: 1,
      has_more: false,
      sort: 'recent',
      order: 'desc',
      pricing_available: true,
    }

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        requests.push(url)
        if (url.startsWith('/api/sessions/transcript')) return jsonResponse(sampleTranscript)
        if (url.startsWith('/api/sessions')) {
          return jsonResponse(url.includes('sel=claude-desktop') ? claudePage : allPage)
        }
        if (url.startsWith('/api/logs')) return jsonResponse(emptyTurns)
        if (url.startsWith('/api/hierarchy')) return jsonResponse({ levels: [], nodes: [] })
        if (url.startsWith('/api/facets')) return jsonResponse({ facets: [] })
        return jsonResponse({})
      }),
    )

    const { wrapper, router } = await mountSessions()

    // Full server-side counts appear on the pills (268 total, including harnesses not on page 1).
    const pills = wrapper.findAll('.h-pill')
    expect(pills.map((p) => p.text().replace(/\s+/g, ' ').trim())).toEqual([
      'All harnesses 268',
      'antigravity 230',
      'pi 30',
      'claude-desktop 8',
    ])
    expect(wrapper.find('.sidebar-summary').text()).toContain('2 workspaces on page')
    expect(wrapper.find('.sidebar-summary').text()).toContain('268 sessions · 1/6')
    expect(wrapper.find('.sidebar-foot').exists()).toBe(true)

    // Move to page 2, then click claude-desktop pill: must query server with sel=claude-desktop&page=1.
    setSessionsPage(2)
    await flushPromises()
    const claudePill = wrapper.findAll('.h-pill').find((p) => p.text().includes('claude-desktop'))
    await claudePill!.trigger('click')
    await flushPromises()

    const latestReq = sessionsRequests()[sessionsRequests().length - 1]
    expect(latestReq).toContain('sel=claude-desktop')
    expect(latestReq).toContain('page=1')
    expect(state.sel).toEqual(['claude-desktop'])
    expect(router.currentRoute.value.query.sel).toBe('claude-desktop')

    // Summary and pagination reflect the filtered server response (8 sessions on 1 page -> footer hidden).
    expect(wrapper.find('.sidebar-summary').text()).toContain('1 workspaces')
    expect(wrapper.find('.sidebar-summary').text()).toContain('8 sessions')
    expect(wrapper.find('.sidebar-foot').exists()).toBe(false)
    // Other harness pills stay visible so switching harnesses remains one click.
    expect(wrapper.findAll('.h-pill')).toHaveLength(4)
    expect(wrapper.findAll('.h-pill')[3].classes()).toContain('active')

    // Partial selection from top hierarchy marks the harness pill as partial; clicking promotes to full harness.
    setSelection(['antigravity|gemini-4-neon'])
    await flushPromises()
    expect(wrapper.findAll('.h-pill')[1].classes()).toContain('partial')
    await wrapper.findAll('.h-pill')[1].trigger('click')
    await flushPromises()
    expect(state.sel).toEqual(['antigravity'])

    // Clicking the active full harness pill toggles back to All harnesses.
    await wrapper.findAll('.h-pill')[1].trigger('click')
    await flushPromises()
    expect(state.sel).toEqual([])
    expect(wrapper.find('.sidebar-foot').exists()).toBe(true)
    wrapper.unmount()
  })
})
