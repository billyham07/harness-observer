import { computed, ref } from 'vue'
import { api, isAbort } from '@/api/client'
import type { UpdateStatus } from '@/api/types'

/**
 * Single owner of software update state: initial status fetch, manual GitHub
 * Release checks, live download/install polling, and post-restart reconnect.
 */
const status = ref<UpdateStatus | null>(null)
const modalOpen = ref(false)
const localError = ref('')
const reconnectTimedOut = ref(false)

let pollTimer: ReturnType<typeof setTimeout> | null = null
let initialized = false

function clearPoll() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
}

export const isBusyState = (st?: UpdateStatus['state']) =>
  st === 'checking' || st === 'downloading' || st === 'verifying' || st === 'installing' || st === 'restarting'

async function fetchStatus() {
  try {
    const res = await api.updateStatus()
    status.value = res
    if (res.error) localError.value = res.error
    scheduleNextPoll(res)
  } catch (err) {
    if (isAbort(err)) return
    // Offline or standalone read-only server without /api/update: keep silent.
  }
}

function scheduleNextPoll(st: UpdateStatus) {
  clearPoll()
  if (st.state === 'checking') {
    pollTimer = setTimeout(() => void fetchStatus(), 600)
    return
  }
  if (st.state === 'downloading' || st.state === 'verifying' || st.state === 'installing') {
    pollTimer = setTimeout(() => void fetchStatus(), 350)
    return
  }
  if (st.state === 'restarting') {
    void waitForRestartAndReload(st.target_version || '', st.current_version)
  }
}

async function waitForRestartAndReload(targetVersion: string, previousVersion: string) {
  clearPoll()
  reconnectTimedOut.value = false
  let sawOffline = false
  const deadline = Date.now() + 30_000

  const probe = async () => {
    if (Date.now() > deadline) {
      reconnectTimedOut.value = true
      return
    }
    try {
      const h = await api.health()
      const versionChanged =
        Boolean(h.version) &&
        ((Boolean(targetVersion) && h.version === targetVersion) || h.version !== previousVersion)
      if (versionChanged || sawOffline) {
        window.location.reload()
        return
      }
    } catch {
      sawOffline = true
    }
    pollTimer = setTimeout(() => void probe(), 600)
  }

  // Give the old process a brief moment to begin shutting down before probing.
  pollTimer = setTimeout(() => void probe(), 700)
}

export function useUpdate() {
  function init() {
    if (initialized) return
    initialized = true
    void fetchStatus()
  }

  function stop() {
    clearPoll()
    initialized = false
  }

  function openModal() {
    modalOpen.value = true
    localError.value = ''
    if (!status.value || (!status.value.checked_at && status.value.state === 'idle')) {
      void checkNow()
    }
  }

  function closeModal() {
    if (status.value?.state === 'installing' || status.value?.state === 'restarting') {
      return
    }
    modalOpen.value = false
  }

  async function checkNow() {
    localError.value = ''
    reconnectTimedOut.value = false
    if (status.value) {
      status.value = { ...status.value, state: 'checking', error: '' }
    }
    try {
      const res = await api.checkUpdate()
      status.value = res
      localError.value = res.error || ''
      scheduleNextPoll(res)
    } catch (err) {
      localError.value = (err as Error).message
      if (status.value) {
        status.value = { ...status.value, state: 'error', error: localError.value }
      }
    }
  }

  async function applyUpdate(force = false) {
    localError.value = ''
    reconnectTimedOut.value = false
    try {
      const res = await api.applyUpdate(force)
      status.value = res
      scheduleNextPoll(res)
    } catch (err) {
      localError.value = (err as Error).message
      await fetchStatus()
    }
  }

  const busy = computed(() => isBusyState(status.value?.state))
  const hasUpdate = computed(() => Boolean(status.value?.update_available))
  const progressPercent = computed<number | null>(() => {
    const s = status.value
    if (!s || s.state !== 'downloading' || !s.total_bytes || s.total_bytes <= 0) return null
    const pct = Math.round(((s.downloaded_bytes ?? 0) / s.total_bytes) * 100)
    return Math.max(0, Math.min(100, pct))
  })

  return {
    status,
    modalOpen,
    localError,
    reconnectTimedOut,
    busy,
    hasUpdate,
    progressPercent,
    init,
    stop,
    openModal,
    closeModal,
    checkNow,
    applyUpdate,
  }
}

/** Test-only helper to reset module-level update state between vitest cases. */
export function resetUpdateStateForTest() {
  clearPoll()
  status.value = null
  modalOpen.value = false
  localError.value = ''
  reconnectTimedOut.value = false
  initialized = false
}
