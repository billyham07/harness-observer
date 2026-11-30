import { ref, shallowRef } from 'vue'
import { api, isAbort } from '@/api/client'
import type { SessionPage, SessionRow } from '@/api/types'
import { t } from '@/i18n'
import { Latest } from '@/lib/latest'
import { useBanner } from './useBanner'
import { setFacets, setHierarchy } from './useFilterOptions'
import { filterParams, state } from './useQueryState'

const page = shallowRef<SessionPage | null>(null)
const loading = ref(false)
const error = ref('')
/** Composite key `${harness}\0${session_id}` for the open session drawer. */
const openKey = ref<string | null>(null)
const latest = new Latest()

export function sessionRowKey(row: Pick<SessionRow, 'harness' | 'session_id'>): string {
  return `${row.harness}\0${row.session_id}`
}

async function load() {
  const { id, signal } = latest.begin()
  const banner = useBanner()
  loading.value = true
  try {
    const params = filterParams()
    const [result, hierarchy, facets] = await Promise.all([
      api.sessions(
        params,
        {
          page: state.sessionsPage,
          page_size: state.sessionsPageSize,
          sort: state.sessionsSort,
          titled_only: state.sessionsTitledOnly ? 1 : undefined,
        },
        signal,
      ),
      api.hierarchy(params, signal),
      api.facets(params, signal),
    ])
    if (!latest.isCurrent(id)) return
    page.value = result
    setHierarchy(hierarchy)
    setFacets(facets.facets ?? [])
    error.value = ''
    banner.clear()
  } catch (err) {
    if (isAbort(err) || !latest.isCurrent(id)) return
    const message = t('query.failed', { error: (err as Error).message })
    page.value = null
    error.value = message
    banner.set(message)
  } finally {
    if (latest.isCurrent(id)) loading.value = false
  }
}

export function emptySessionsMessage(result: SessionPage | null): string {
  const empty = result?.empty_state
  if (!empty) return t('sessions.empty.page')
  if (empty.reason === 'not-ingested') return t('logs.empty.ingest')
  if (empty.reason === 'empty-range') return t('sessions.empty.range')
  return t('sessions.empty.filters')
}

export function useSessions() {
  const openDrawer = (row: SessionRow) => {
    openKey.value = sessionRowKey(row)
  }
  const closeDrawer = () => {
    openKey.value = null
  }
  return { page, loading, error, openKey, load, openDrawer, closeDrawer, emptySessionsMessage }
}
