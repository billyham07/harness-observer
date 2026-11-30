import type { SessionRow } from '@/api/types'

export interface WorkspaceGroup {
  key: string
  name: string
  path: string | null
  sessions: SessionRow[]
  totalTokens: number
  totalTurns: number
}

function normalizePathKey(raw: string): string {
  return raw.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}

function baseName(raw: string): string {
  const clean = raw.replace(/\\/g, '/').replace(/\/+$/, '')
  if (!clean) return ''
  const idx = clean.lastIndexOf('/')
  return idx >= 0 ? clean.slice(idx + 1) : clean
}

/**
 * Groups sessions by workspace (cwd when present, otherwise project name),
 * preserving the server's sort order for both workspaces and child sessions.
 */
export function groupSessionsByWorkspace(rows: SessionRow[], unassignedLabel: string): WorkspaceGroup[] {
  const map = new Map<string, WorkspaceGroup>()
  const order: WorkspaceGroup[] = []

  for (const row of rows) {
    const cwd = row.cwd?.trim() || ''
    const project = row.project?.trim() || ''
    let key = '__unassigned__'
    let name = unassignedLabel
    let path: string | null = null

    if (cwd) {
      key = `cwd:${normalizePathKey(cwd)}`
      name = project || baseName(cwd) || cwd
      path = cwd
    } else if (project) {
      key = `proj:${project.toLowerCase()}`
      name = project
    }

    let group = map.get(key)
    if (!group) {
      group = {
        key,
        name,
        path,
        sessions: [],
        totalTokens: 0,
        totalTurns: 0,
      }
      map.set(key, group)
      order.push(group)
    }
    group.sessions.push(row)
    group.totalTokens += Number(row.observed_tokens || 0)
    group.totalTurns += Number(row.turns || 0)
  }

  return order
}
