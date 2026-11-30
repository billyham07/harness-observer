export type HarnessTone =
  | 'antigravity'
  | 'claude'
  | 'codex'
  | 'opencode'
  | 'pi'
  | 'grok'
  | 'other'

/** Maps a harness identifier to a consistent badge colour tone. */
export function harnessTone(harness: string | null | undefined): HarnessTone {
  const v = (harness || '').toLowerCase()
  if (v.startsWith('antigravity')) return 'antigravity'
  if (v.startsWith('claude')) return 'claude'
  if (v.startsWith('codex')) return 'codex'
  if (v.startsWith('opencode')) return 'opencode'
  if (v === 'pi' || v === 'omp' || v.startsWith('pi-') || v.startsWith('omp-')) return 'pi'
  if (v.startsWith('grok')) return 'grok'
  return 'other'
}

export function harnessBadgeClass(harness: string | null | undefined): string {
  return `h-badge tone-${harnessTone(harness)}`
}
