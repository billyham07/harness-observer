<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { t } from '@/i18n'
import { fmtTime } from '@/lib/format'
import { renderMarkdown } from '@/lib/markdown'
import { useUpdate } from '@/composables/useUpdate'
import Icon from './Icon.vue'

const {
  status,
  modalOpen,
  localError,
  reconnectTimedOut,
  busy,
  hasUpdate,
  progressPercent,
  closeModal,
  checkNow,
  applyUpdate,
} = useUpdate()

function formatBytes(n?: number): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

const errorMessage = computed(() => localError.value || status.value?.error || '')
const latest = computed(() => status.value?.latest ?? null)
const canInstallUpdate = computed(
  () => Boolean(status.value?.can_self_update && latest.value?.asset_url && hasUpdate.value && !busy.value),
)
const canInstallDevRelease = computed(
  () =>
    Boolean(
      status.value?.is_dev_build &&
        status.value?.can_self_update &&
        latest.value?.asset_url &&
        !hasUpdate.value &&
        !busy.value,
    ),
)
const locked = computed(() => status.value?.state === 'installing' || status.value?.state === 'restarting')

const progressText = computed(() => {
  const s = status.value
  if (!s) return ''
  const ver = s.target_version || s.latest?.tag_name || ''
  switch (s.state) {
    case 'checking':
      return t('update.checking')
    case 'downloading':
      if (s.total_bytes && s.total_bytes > 0) {
        return t('update.progress.downloading', {
          version: ver,
          done: formatBytes(s.downloaded_bytes),
          total: formatBytes(s.total_bytes),
        })
      }
      return t('update.progress.downloadingUnknown', {
        version: ver,
        done: formatBytes(s.downloaded_bytes),
      })
    case 'verifying':
      return t('update.progress.verifying')
    case 'installing':
      return t('update.progress.installing')
    case 'restarting':
      return t('update.progress.restarting')
    case 'done':
      return t('update.progress.done', { version: ver })
    default:
      return ''
  }
})

const releaseNotesHTML = computed(() => (latest.value?.body ? renderMarkdown(latest.value.body) : ''))

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && modalOpen.value) {
    closeModal()
  }
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <Teleport to="body">
    <div
      v-if="modalOpen"
      class="upd-backdrop"
      role="dialog"
      aria-modal="true"
      :aria-label="t('update.title')"
      @click.self="closeModal"
    >
      <div class="upd-card">
        <header class="upd-head">
          <div class="upd-title-wrap">
            <Icon name="download" class="upd-ico" />
            <h2>{{ t('update.title') }}</h2>
          </div>
          <button
            type="button"
            class="upd-close"
            :disabled="locked"
            :aria-label="t('logs.close')"
            @click="closeModal"
          >
            <Icon name="close" />
          </button>
        </header>

        <div class="upd-body">
          <dl class="upd-meta">
            <dt>{{ t('update.current') }}</dt>
            <dd class="code">{{ status?.current_version || '—' }}</dd>

            <dt>{{ t('update.platform') }}</dt>
            <dd class="code">{{ status?.platform || '—' }}</dd>

            <dt>{{ t('update.latest') }}</dt>
            <dd>
              <span v-if="latest" class="code">{{ latest.tag_name }}</span>
              <span v-else class="muted">—</span>
            </dd>

            <template v-if="latest?.published_at">
              <dt>{{ t('update.published') }}</dt>
              <dd class="num">{{ fmtTime(latest.published_at) }}</dd>
            </template>

            <template v-if="latest?.asset_name">
              <dt>{{ t('update.asset') }}</dt>
              <dd class="code">
                {{ latest.asset_name }}
                <span v-if="latest.asset_size" class="muted">({{ formatBytes(latest.asset_size) }})</span>
              </dd>
            </template>
          </dl>

          <div v-if="progressText" class="upd-banner upd-banner-info" role="status">
            <div class="upd-progress-row">
              <span>{{ progressText }}</span>
              <span v-if="progressPercent !== null" class="num">{{ progressPercent }}%</span>
            </div>
            <div v-if="status?.state === 'downloading'" class="upd-bar">
              <div
                class="upd-bar-fill"
                :class="{ indeterminate: progressPercent === null }"
                :style="progressPercent !== null ? { width: `${progressPercent}%` } : undefined"
              />
            </div>
          </div>

          <div v-else-if="hasUpdate && latest" class="upd-banner upd-banner-accent">
            {{ t('update.status.available', { version: latest.tag_name }) }}
          </div>

          <div v-else-if="status?.is_dev_build && latest" class="upd-banner upd-banner-muted">
            {{ t('update.status.devBuild') }}
          </div>

          <div v-else-if="latest && !errorMessage" class="upd-banner upd-banner-ok">
            {{ t('update.status.upToDate') }}
          </div>

          <div v-else-if="!latest && !errorMessage" class="upd-banner upd-banner-muted">
            {{ t('update.status.notChecked') }}
          </div>

          <div v-if="latest && !latest.asset_url && status?.platform" class="upd-banner upd-banner-warn">
            {{ t('update.status.noAsset', { platform: status.platform }) }}
          </div>

          <div v-if="status && !status.can_self_update && status.self_update_reason" class="upd-banner upd-banner-warn">
            {{ status.self_update_reason }}
          </div>

          <div v-if="errorMessage" class="upd-banner upd-banner-err" role="alert">
            {{ errorMessage }}
          </div>

          <div v-if="reconnectTimedOut" class="upd-banner upd-banner-warn" role="alert">
            {{ t('update.reconnectTimeout') }}
          </div>

          <section v-if="latest" class="upd-notes-sec">
            <h3>{{ t('update.notes') }}</h3>
            <div v-if="releaseNotesHTML" class="upd-notes" v-html="releaseNotesHTML" />
            <p v-else class="muted upd-notes-empty">{{ t('update.noNotes') }}</p>
          </section>
        </div>

        <footer class="upd-foot">
          <a
            v-if="latest?.html_url"
            class="btn btn-sm"
            :href="latest.html_url"
            target="_blank"
            rel="noopener noreferrer"
          >
            <Icon name="external" class="btn-ico" />
            {{ t('update.openGithub') }}
          </a>

          <div class="upd-foot-right">
            <button type="button" class="btn btn-sm" :disabled="busy" @click="checkNow()">
              {{ status?.state === 'checking' ? t('update.checking') : t('update.checkNow') }}
            </button>

            <button
              v-if="canInstallUpdate"
              type="button"
              class="btn btn-sm btn-primary"
              @click="applyUpdate(false)"
            >
              <Icon name="download" class="btn-ico" />
              {{ t('update.applyNow') }}
            </button>

            <button
              v-else-if="canInstallDevRelease && latest"
              type="button"
              class="btn btn-sm"
              @click="applyUpdate(true)"
            >
              <Icon name="download" class="btn-ico" />
              {{ t('update.installRelease', { version: latest.tag_name }) }}
            </button>
          </div>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.upd-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1800;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(10, 14, 22, 0.62);
}

.upd-card {
  width: min(560px, 100%);
  max-height: 86vh;
  display: flex;
  flex-direction: column;
  border: 1px solid var(--line-strong);
  border-radius: var(--r-3);
  background: var(--surface);
  color: var(--ink);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.36);
  overflow: hidden;
}

.upd-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px 18px;
  border-bottom: 1px solid var(--line);
  background: var(--surface-subtle);
}

.upd-title-wrap {
  display: flex;
  align-items: center;
  gap: 8px;
}

.upd-head h2 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
}

.upd-ico {
  width: 16px;
  height: 16px;
  color: var(--accent);
}

.upd-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: var(--r-2);
  background: transparent;
  color: var(--muted);
  cursor: pointer;
}

.upd-close:hover:not(:disabled) {
  background: var(--surface-2);
  color: var(--ink);
}

.upd-close:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.upd-body {
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  overflow-y: auto;
}

.upd-meta {
  margin: 0;
  display: grid;
  grid-template-columns: 112px minmax(0, 1fr);
  gap: 6px 12px;
  font-size: 12.5px;
}

.upd-meta dt {
  color: var(--muted);
}

.upd-meta dd {
  margin: 0;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.upd-banner {
  padding: 10px 12px;
  border-radius: var(--r-2);
  border: 1px solid var(--line);
  font-size: 12.5px;
  line-height: 1.5;
}

.upd-banner-info,
.upd-banner-accent {
  background: var(--accent-soft);
  border-color: var(--accent-border);
  color: var(--accent);
}

.upd-banner-ok {
  background: var(--surface-subtle);
  border-color: var(--ok);
  color: var(--ok);
}

.upd-banner-muted {
  background: var(--surface-subtle);
  color: var(--muted);
}

.upd-banner-warn {
  background: var(--warn-soft);
  border-color: var(--warn);
  color: var(--warn);
}

.upd-banner-err {
  background: var(--error-soft);
  border-color: var(--error);
  color: var(--error);
}

.upd-progress-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.upd-bar {
  margin-top: 8px;
  height: 6px;
  border-radius: 999px;
  background: var(--surface-2);
  overflow: hidden;
}

.upd-bar-fill {
  height: 100%;
  border-radius: 999px;
  background: var(--accent);
  transition: width 0.2s ease;
}

.upd-bar-fill.indeterminate {
  width: 40%;
}

.upd-notes-sec {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.upd-notes-sec h3 {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--muted);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.upd-notes {
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-subtle);
  font-size: 12.5px;
  line-height: 1.6;
  max-height: 220px;
  overflow-y: auto;
  overflow-wrap: anywhere;
}

.upd-notes :deep(p) {
  margin: 0 0 6px;
}

.upd-notes :deep(p:last-child) {
  margin-bottom: 0;
}

.upd-notes :deep(ul),
.upd-notes :deep(ol) {
  margin: 4px 0 6px;
  padding-left: 18px;
}

.upd-notes :deep(a) {
  color: var(--accent);
}

.upd-notes-empty {
  margin: 0;
  font-size: 12.5px;
}

.upd-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 12px 18px;
  border-top: 1px solid var(--line);
  background: var(--surface-subtle);
}

.upd-foot-right {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 8px;
}

.btn-ico {
  width: 13px;
  height: 13px;
}

@media (prefers-reduced-motion: reduce) {
  .upd-bar-fill {
    transition: none;
  }
}
</style>
