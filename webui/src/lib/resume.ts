import type { SessionRow } from '@/api/types'

export interface ResumeCommand {
  /** Direct CLI invocation to reopen this session. */
  command: string
  /** Same command prefixed with entering the recorded working directory. */
  withDir: string | null
}

function quoteArg(v: string): string {
  if (!v) return '""'
  if (/^[A-Za-z0-9_./:\\=-]+$/.test(v)) return v
  return `"${v.replace(/"/g, '\\"')}"`
}

function quoteDir(cwd: string): string {
  return `"${cwd.replace(/"/g, '\\"')}"`
}

/**
 * Builds the verified native CLI resume command for harnesses that support
 * reopening a session by ID. Returns null for desktop-only or unverified
 * harnesses so no fictitious command is ever shown.
 */
export function resumeCommand(
  row: Pick<SessionRow, 'harness' | 'session_id' | 'cwd'>,
): ResumeCommand | null {
  const id = row.session_id.trim()
  if (!id) return null
  const qid = quoteArg(id)
  let command: string | null = null
  switch (row.harness) {
    case 'antigravity-cli':
      command = `agy --conversation ${qid}`
      break
    case 'pi':
      command = `pi --session ${qid}`
      break
    case 'omp':
      command = `omp --resume=${qid}`
      break
    case 'codex':
    case 'codex-cli':
    case 'codex-desktop':
    case 'codex-ide':
      command = `codex resume ${qid}`
      break
    case 'claude':
    case 'claude-code':
    case 'claude-desktop':
    case 'claude-ide':
      command = `claude --resume ${qid}`
      break
    case 'opencode':
      command = `opencode -s ${qid}`
      break
    default:
      return null
  }
  const cwd = row.cwd?.trim() || ''
  return {
    command,
    withDir: cwd ? `cd ${quoteDir(cwd)} && ${command}` : null,
  }
}
