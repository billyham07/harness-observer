import type {
  CatalogModel,
  FacetsResponse,
  Hierarchy,
  IngestStatus,
  LogPage,
  PricingOverride,
  PricingResponse,
  QueryResponse,
  SessionPage,
  SessionTranscript,
  UnpricedModel,
  UpdateStatus,
} from './types'

/** Scalar values a request accepts as an extra query parameter. */
export type Param = string | number | undefined

export class ApiError extends Error {
  readonly status: number
  constructor(message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

/**
 * getJSON issues one read against the local API.
 *
 * `params` is the caller's already-serialized filter — the one owner of filter
 * serialization is useQueryState, and passing its output through untouched is
 * what keeps the chart, the tables and the Logs page from ever disagreeing
 * about which window they are describing.
 */
export async function getJSON<T>(
  path: string,
  params: URLSearchParams,
  extra: Record<string, Param> = {},
  signal?: AbortSignal,
): Promise<T> {
  const search = new URLSearchParams(params)
  for (const [key, value] of Object.entries(extra)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const query = search.toString()
  const res = await fetch(query ? `${path}?${query}` : path, {
    headers: { Accept: 'application/json' },
    signal,
  })
  if (!res.ok) {
    const detail = (await res.text()).trim()
    throw new ApiError(detail || res.statusText, res.status)
  }
  return (await res.json()) as T
}

/** sendJSON is used only for local settings and explicit refresh actions. */
async function sendJSON<T>(path: string, method: 'POST' | 'PUT' | 'DELETE', body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { Accept: 'application/json', ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    const detail = (await res.text()).trim()
    throw new ApiError(detail || res.statusText, res.status)
  }
  return (await res.json()) as T
}

export const api = {
  query: (params: URLSearchParams, extra?: Record<string, Param>, signal?: AbortSignal) =>
    getJSON<QueryResponse>('/api/query', params, extra, signal),

  hierarchy: (params: URLSearchParams, signal?: AbortSignal) =>
    getJSON<Hierarchy>('/api/hierarchy', params, {}, signal),

  facets: (params: URLSearchParams, signal?: AbortSignal) =>
    getJSON<FacetsResponse>('/api/facets', params, {}, signal),

  logs: (params: URLSearchParams, extra: Record<string, Param>, signal?: AbortSignal) =>
    getJSON<LogPage>('/api/logs', params, extra, signal),

  sessions: (params: URLSearchParams, extra: Record<string, Param>, signal?: AbortSignal) =>
    getJSON<SessionPage>('/api/sessions', params, extra, signal),

  sessionTranscript: (harness: string, sessionId: string, signal?: AbortSignal) =>
    getJSON<SessionTranscript>(
      '/api/sessions/transcript',
      new URLSearchParams(),
      { harness, session_id: sessionId },
      signal,
    ),

  sessionMediaUrl: (harness: string, sessionId: string, mediaId: string): string => {
    const q = new URLSearchParams({ harness, session_id: sessionId, media_id: mediaId })
    return `/api/sessions/media?${q.toString()}`
  },

  pricing: (params: URLSearchParams, signal?: AbortSignal) =>
    getJSON<PricingResponse>('/api/pricing', params, {}, signal).catch(
      () => ({ available: false }) as PricingResponse,
    ),

  pricingCatalog: (query = '', limit = 200) =>
    getJSON<{ models: CatalogModel[]; count: number }>(
      '/api/pricing/catalog',
      new URLSearchParams(),
      { q: query, limit },
    ),

  pricingOverrides: () =>
    getJSON<{ overrides: PricingOverride[]; path: string }>('/api/pricing/overrides', new URLSearchParams()),

  unpricedModels: (params: URLSearchParams, signal?: AbortSignal) =>
    getJSON<{ models: UnpricedModel[]; count: number }>('/api/pricing/unpriced', params, { limit: 100 }, signal),

  savePricingOverride: (override: PricingOverride) =>
    sendJSON<unknown>('/api/pricing/overrides', 'PUT', override),

  deletePricingOverride: (model: string) =>
    sendJSON<unknown>(`/api/pricing/overrides?model=${encodeURIComponent(model)}`, 'DELETE'),

  refreshPricing: () => sendJSON<{ status?: unknown; error?: string }>('/api/pricing/refresh', 'POST'),

  status: (signal?: AbortSignal) => getJSON<IngestStatus>('/api/status', new URLSearchParams(), {}, signal),

  health: (signal?: AbortSignal) =>
    getJSON<{ status: string; version?: string }>('/api/health', new URLSearchParams(), {}, signal),

  updateStatus: (signal?: AbortSignal) =>
    getJSON<UpdateStatus>('/api/update', new URLSearchParams(), {}, signal),

  checkUpdate: () => sendJSON<UpdateStatus>('/api/update/check', 'POST'),

  applyUpdate: async (force = false): Promise<UpdateStatus> => {
    const res = await fetch('/api/update/apply', {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ force }),
    })
    const text = await res.text()
    try {
      const parsed = JSON.parse(text) as UpdateStatus
      if (!res.ok) {
        throw new ApiError(parsed.error || res.statusText, res.status)
      }
      return parsed
    } catch (err) {
      if (err instanceof ApiError) throw err
      throw new ApiError(text.trim() || res.statusText, res.status)
    }
  },

  /** Ask for an ingestion run. The outcome is read back from /api/status. */
  scan: async (): Promise<void> => {
    const res = await fetch('/api/refresh', { method: 'POST' })
    if (!res.ok) throw new ApiError((await res.text()).trim() || res.statusText, res.status)
  },
}

/** True when a rejection is just an aborted in-flight request, not a failure. */
export function isAbort(err: unknown): boolean {
  return err instanceof DOMException ? err.name === 'AbortError' : (err as { name?: string })?.name === 'AbortError'
}
