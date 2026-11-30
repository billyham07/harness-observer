import { describe, expect, it } from 'vitest'
import type { SessionRow } from '@/api/types'
import { groupSessionsByWorkspace } from './workspaces'

const makeRow = (over: Partial<SessionRow>): SessionRow => ({
  harness: 'claude-code',
  session_id: 's1',
  session_title: 'Test',
  client: null,
  provider: null,
  model: null,
  reasoning_effort: null,
  project: null,
  cwd: null,
  git_branch: null,
  source_file: '',
  first_seen: '2026-11-30T07:00:00Z',
  last_seen: '2026-11-30T08:00:00Z',
  turns: 2,
  input_tokens: 100,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  prompt_tokens: 100,
  output_tokens: 50,
  reasoning_tokens: 0,
  observed_tokens: 150,
  tool_calls: 0,
  tool_errors: null,
  tool_error_evidence: '',
  reported_cost_usd: null,
  ...over,
})

describe('groupSessionsByWorkspace', () => {
  it('merges sessions sharing a workspace path across harnesses and case differences', () => {
    const groups = groupSessionsByWorkspace(
      [
        makeRow({ harness: 'claude-code', session_id: 'a', cwd: 'C:\\Work\\Repo\\', project: 'Repo', observed_tokens: 200 }),
        makeRow({ harness: 'codex-cli', session_id: 'b', cwd: 'c:/work/repo', project: 'Repo', observed_tokens: 300 }),
        makeRow({ harness: 'pi', session_id: 'c', cwd: null, project: null, observed_tokens: 50 }),
      ],
      '(unassigned)',
    )
    expect(groups).toHaveLength(2)
    expect(groups[0].name).toBe('Repo')
    expect(groups[0].sessions.map((s) => s.session_id)).toEqual(['a', 'b'])
    expect(groups[0].totalTokens).toBe(500)
    expect(groups[1].name).toBe('(unassigned)')
    expect(groups[1].sessions.map((s) => s.session_id)).toEqual(['c'])
  })
})
