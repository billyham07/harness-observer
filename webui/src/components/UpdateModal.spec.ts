import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { UpdateStatus } from '@/api/types'
import { setLang } from '@/i18n'
import { resetUpdateStateForTest, useUpdate } from '@/composables/useUpdate'
import UpdateModal from './UpdateModal.vue'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

const availableStatus: UpdateStatus = {
  current_version: 'v0.1.9',
  platform: 'windows-amd64',
  repo: 'billyham07/harness-observer',
  state: 'idle',
  update_available: true,
  is_dev_build: false,
  can_self_update: true,
  checked_at: '2026-12-01T10:00:00Z',
  latest: {
    tag_name: 'v0.2.0',
    name: 'v0.2.0',
    body: '- Added self-updater',
    html_url: 'https://github.com/billyham07/harness-observer/releases/tag/v0.2.0',
    published_at: '2026-12-01T09:00:00Z',
    asset_name: 'harness-observer_v0.2.0_windows-amd64.zip',
    asset_url: 'https://github.com/billyham07/harness-observer/releases/download/v0.2.0/harness-observer_v0.2.0_windows-amd64.zip',
    asset_size: 18 * 1024 * 1024,
  },
}

describe('UpdateModal', () => {
  beforeEach(() => {
    setLang('en')
    resetUpdateStateForTest()
  })

  afterEach(() => {
    resetUpdateStateForTest()
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  it('checks GitHub Releases on open and triggers self-update on click', async () => {
    const calls: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        calls.push(`${init?.method ?? 'GET'} ${url}`)
        if (url === '/api/update/check') return jsonResponse(availableStatus)
        if (url === '/api/update/apply') {
          return jsonResponse({
            ...availableStatus,
            state: 'done',
            target_version: 'v0.2.0',
            update_available: false,
          })
        }
        return jsonResponse(availableStatus)
      }),
    )

    const wrapper = mount(UpdateModal)
    useUpdate().openModal()
    await flushPromises()

    expect(calls).toContain('POST /api/update/check')
    const modal = document.body.querySelector('.upd-card')
    expect(modal?.textContent).toContain('v0.1.9')
    expect(modal?.textContent).toContain('v0.2.0')
    expect(modal?.textContent).toContain('Added self-updater')

    const applyBtn = Array.from(document.body.querySelectorAll('.upd-foot button')).find((b) =>
      b.textContent?.includes('Download & update'),
    ) as HTMLButtonElement | undefined
    expect(applyBtn).toBeTruthy()
    applyBtn!.click()
    await flushPromises()

    expect(calls).toContain('POST /api/update/apply')
    expect(document.body.querySelector('.upd-card')?.textContent).toContain('Updated to v0.2.0')
    wrapper.unmount()
  })
})
