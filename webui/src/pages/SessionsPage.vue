<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { NCheckbox, NInput, NPagination, NSelect } from 'naive-ui'
import type { SessionRow, SessionSort } from '@/api/types'
import Icon from '@/components/Icon.vue'
import SessionDetailPane from '@/components/SessionDetailPane.vue'
import {
  filterSignature,
  openSessionLogs,
  setRange,
  setSelection,
  setSessionsPage,
  setSessionsPageSize,
  setSessionsSearch,
  setSessionsSort,
  setSessionsTitledOnly,
  state,
} from '@/composables/useQueryState'
import { sessionRowKey, useSessions } from '@/composables/useSessions'
import { t } from '@/i18n'
import { exact, fmt, fmtTime, shortId } from '@/lib/format'
import { harnessBadgeClass } from '@/lib/harness'
import { escapeTupleSegment, splitTuple } from '@/lib/hierarchy'
import { groupSessionsByWorkspace } from '@/lib/workspaces'

const { page, loading, error, openKey, load, openDrawer, emptySessionsMessage } = useSessions()

const request = computed(
  () =>
    `${filterSignature.value}|${state.sessionsPage}|${state.sessionsPageSize}|${state.sessionsSort}|${state.sessionsTitledOnly ? 1 : 0}`,
)
watch(request, () => void load(), { immediate: true })

const searchInput = ref(state.sessionsSearch)
let searchTimer: ReturnType<typeof setTimeout> | null = null

watch(
  () => state.sessionsSearch,
  (v) => {
    if (v !== searchInput.value) searchInput.value = v
  },
)

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

function onSearchInput(v: string) {
  searchInput.value = v
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    if (searchInput.value.trim() !== state.sessionsSearch) {
      setSessionsSearch(searchInput.value)
    }
  }, 240)
}

function commitSearch() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  if (searchInput.value.trim() !== state.sessionsSearch) {
    setSessionsSearch(searchInput.value)
  }
}

const rows = computed(() => page.value?.rows ?? [])

interface HarnessPill {
  harness: string
  path: string
  count: number
  state: '' | 'full' | 'partial'
}

/**
 * Sidebar harness pills reflect full server-side session counts across all
 * pages (excluding the harness/hierarchy selection itself) and write directly
 * to the single committed `state.sel` filter so counts, URL, top FilterBar,
 * workspace list, and pagination always agree.
 */
const harnessPills = computed<HarnessPill[]>(() => {
  const result = page.value
  if (!result) return []

  const counts = new Map<string, number>()
  if (result.harness_counts !== undefined) {
    for (const item of result.harness_counts) {
      counts.set(item.harness, Number(item.sessions || 0))
    }
  } else if (result.pages <= 1) {
    for (const r of rows.value) {
      counts.set(r.harness, (counts.get(r.harness) ?? 0) + 1)
    }
  }

  // Keep any selected harness visible even if it currently matches 0 sessions
  // under the active search/range/titled_only filters (stale selection).
  const selectedHarnesses = new Set<string>()
  for (const s of state.sel) {
    const h = splitTuple(s)[0]
    if (h) {
      selectedHarnesses.add(h)
      if (!counts.has(h)) counts.set(h, 0)
    }
  }

  const ordered = [...counts.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  return ordered.map(([harness, count]) => {
    const path = escapeTupleSegment(harness)
    let pillState: '' | 'full' | 'partial' = ''
    if (state.sel.length === 1 && state.sel[0] === path) {
      pillState = 'full'
    } else if (selectedHarnesses.has(harness)) {
      pillState = 'partial'
    }
    return { harness, path, count, state: pillState }
  })
})

const allHarnessTotal = computed(() => harnessPills.value.reduce((sum, item) => sum + item.count, 0))
const showHarnessPills = computed(() => harnessPills.value.length > 1 || state.sel.length > 0)

function selectAllHarnesses() {
  if (state.sel.length > 0) setSelection([])
}

function selectHarnessPill(pill: HarnessPill) {
  if (pill.state === 'full') {
    setSelection([])
  } else {
    setSelection([pill.path])
  }
}

const workspaces = computed(() =>
  groupSessionsByWorkspace(rows.value, t('sessions.workspace.unknown')),
)

// Keep a valid selected session so the right-hand workspace opens immediately.
watch(
  rows,
  (list) => {
    if (!list.length) return
    if (!openKey.value || !list.some((r) => sessionRowKey(r) === openKey.value)) {
      openDrawer(list[0])
    }
  },
  { immediate: true },
)

const selectedRow = computed<SessionRow | null>(
  () => rows.value.find((r) => sessionRowKey(r) === openKey.value) ?? rows.value[0] ?? null,
)

const collapsed = reactive<Record<string, boolean>>({})
function toggleWorkspace(key: string) {
  collapsed[key] = !collapsed[key]
}

const sortOptions = computed(() => [
  { label: t('sessions.sort.recent'), value: 'recent' as SessionSort },
  { label: t('sessions.sort.tokens'), value: 'tokens' as SessionSort },
  { label: t('sessions.sort.turns'), value: 'turns' as SessionSort },
  { label: t('sessions.sort.title'), value: 'title' as SessionSort },
])

const sizeOptions = [20, 50, 100].map((n) => ({ label: String(n), value: n }))

const isPaginated = computed(() => Boolean(page.value && (page.value.pages > 1 || page.value.page > 1)))

const workspacesLabel = computed(() =>
  isPaginated.value
    ? t('sessions.workspacesPage', { n: exact(workspaces.value.length) })
    : t('sessions.workspaces', { n: exact(workspaces.value.length) }),
)

const countLabel = computed(() => {
  if (!page.value) return ''
  if (isPaginated.value) {
    return t('sessions.count', {
      n: exact(page.value.total),
      page: page.value.page,
      pages: Math.max(1, page.value.pages),
    })
  }
  return t('sessions.countSingle', { n: exact(page.value.total) })
})

function searchAllTime() {
  setRange('', '', 'all')
}
</script>

<template>
  <div class="workbench">
    <aside class="sidebar" :aria-label="t('nav.sessions')">
      <div class="sidebar-top">
        <div class="search-row">
          <NInput
            :value="searchInput"
            size="small"
            clearable
            :placeholder="t('sessions.search.ph')"
            @update:value="onSearchInput"
            @change="commitSearch"
            @keyup.enter="commitSearch"
            @clear="setSessionsSearch('')"
          >
            <template #prefix>
              <Icon name="search" class="search-ico" />
            </template>
          </NInput>
        </div>

        <div class="controls-row">
          <NSelect
            class="sort-select"
            size="small"
            :value="state.sessionsSort"
            :options="sortOptions"
            @update:value="setSessionsSort($event as SessionSort)"
          />

          <NCheckbox
            :checked="state.sessionsTitledOnly"
            size="small"
            @update:checked="setSessionsTitledOnly(Boolean($event))"
          >
            {{ t('sessions.titledOnly') }}
          </NCheckbox>

          <button
            v-if="state.preset !== 'all'"
            type="button"
            class="btn btn-sm btn-ghost all-time"
            @click="searchAllTime"
          >
            {{ t('sessions.allTime') }}
          </button>
        </div>

        <div v-if="showHarnessPills" class="harness-pills">
          <button
            type="button"
            class="h-pill"
            :class="{ active: state.sel.length === 0 }"
            @click="selectAllHarnesses"
          >
            {{ t('sessions.harnessAll') }}
            <span class="pill-n num">{{ exact(allHarnessTotal) }}</span>
          </button>
          <button
            v-for="pill in harnessPills"
            :key="pill.harness"
            type="button"
            class="h-pill"
            :class="{ active: pill.state === 'full', partial: pill.state === 'partial' }"
            @click="selectHarnessPill(pill)"
          >
            {{ pill.harness }}
            <span class="pill-n num">{{ exact(pill.count) }}</span>
          </button>
        </div>

        <div class="sidebar-summary">
          <span class="num">{{ workspacesLabel }}</span>
          <span class="num">{{ countLabel }}</span>
        </div>
      </div>

      <div class="tree-scroll">
        <div v-if="loading && !rows.length" class="empty">{{ t('loading') }}</div>
        <div v-else-if="!workspaces.length" class="empty">{{ error || emptySessionsMessage(page) }}</div>

        <div v-else class="workspace-list">
          <section v-for="ws in workspaces" :key="ws.key" class="ws-group">
            <button
              type="button"
              class="ws-head"
              :aria-expanded="!collapsed[ws.key]"
              :title="ws.path || ws.name"
              @click="toggleWorkspace(ws.key)"
            >
              <Icon :name="collapsed[ws.key] ? 'chevron-right' : 'chevron-down'" class="ws-chevron" />
              <Icon name="folder" class="ws-folder" />
              <span class="ws-info">
                <span class="ws-name">{{ ws.name }}</span>
                <span v-if="ws.path" class="ws-path code">{{ ws.path }}</span>
              </span>
              <span class="ws-count num">{{ ws.sessions.length }}</span>
            </button>

            <div v-if="!collapsed[ws.key]" class="ws-sessions">
              <button
                v-for="row in ws.sessions"
                :key="sessionRowKey(row)"
                type="button"
                class="session-item"
                :class="{ active: selectedRow && sessionRowKey(selectedRow) === sessionRowKey(row) }"
                @click="openDrawer(row)"
              >
                <div class="item-top">
                  <span :class="harnessBadgeClass(row.harness)">{{ row.harness }}</span>
                  <span class="item-time num" :title="row.last_seen">{{ fmtTime(row.last_seen) }}</span>
                </div>

                <div class="item-title" :class="{ untitled: !row.session_title?.trim() }">
                  {{ row.session_title?.trim() || t('sessions.untitled') }}
                </div>

                <div class="item-foot">
                  <span class="item-model" :title="row.model || row.session_id">
                    {{ row.model || shortId(row.session_id) }}
                  </span>
                  <span class="item-stats num">
                    {{ exact(row.turns) }}t · {{ fmt(row.observed_tokens) }}
                  </span>
                </div>
              </button>
            </div>
          </section>
        </div>
      </div>

      <footer v-if="isPaginated && page" class="sidebar-foot">
        <NPagination
          :page="page.page"
          :page-count="Math.max(1, page.pages)"
          :page-slot="5"
          size="small"
          @update:page="setSessionsPage"
        />
        <NSelect
          class="size-select"
          size="tiny"
          :value="state.sessionsPageSize"
          :options="sizeOptions"
          @update:value="setSessionsPageSize($event as number)"
        />
      </footer>
    </aside>

    <section class="main-canvas">
      <SessionDetailPane
        v-if="selectedRow"
        :row="selectedRow"
        @open-logs="(id) => openSessionLogs(id)"
      />
      <div v-else class="canvas-empty">
        <div class="empty-card">
          <h3>{{ t('nav.sessions') }}</h3>
          <p>{{ error || (page ? emptySessionsMessage(page) : t('sessions.selectPrompt')) }}</p>
          <button v-if="state.preset !== 'all'" type="button" class="btn btn-sm btn-primary" @click="searchAllTime">
            {{ t('sessions.allTime') }}
          </button>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.workbench {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 370px minmax(0, 1fr);
  background: var(--bg);
  overflow: hidden;
}

.sidebar {
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--surface);
  border-right: 1px solid var(--line);
}

.sidebar-top {
  flex: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px 10px;
  border-bottom: 1px solid var(--line);
  background: var(--surface);
}

.search-ico {
  width: 14px;
  height: 14px;
  color: var(--muted);
}

.controls-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.sort-select {
  width: 120px;
}

.all-time {
  margin-left: auto;
  height: 24px;
  padding: 0 8px;
  font-size: 11.5px;
  color: var(--accent);
}

.harness-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.h-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 8px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--surface-subtle);
  color: var(--ink-2);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  transition:
    background-color 0.14s ease,
    border-color 0.14s ease,
    color 0.14s ease;
}

.h-pill:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.h-pill.active {
  background: var(--accent-soft);
  border-color: var(--accent);
  color: var(--accent);
}

.h-pill.partial {
  background: var(--accent-soft);
  border-style: dashed;
  border-color: var(--accent);
  color: var(--accent);
}

.pill-n {
  font-size: 10.5px;
  opacity: 0.78;
}

.sidebar-summary {
  display: flex;
  justify-content: space-between;
  font-size: 11.5px;
  color: var(--muted);
}

.tree-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 8px 10px 16px;
}

.workspace-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.ws-group {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.ws-head {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 7px 8px;
  border: 0;
  border-radius: var(--r-2);
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.ws-head:hover {
  background: var(--surface-2);
}

.ws-chevron {
  width: 13px;
  height: 13px;
  color: var(--muted);
}

.ws-folder {
  width: 14px;
  height: 14px;
  color: var(--accent);
}

.ws-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.ws-name {
  font-size: 12.5px;
  font-weight: 700;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ws-path {
  font-size: 10.5px;
  color: var(--muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ws-count {
  flex: none;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--surface-2);
  color: var(--muted);
  font-size: 11px;
  font-weight: 600;
}

.ws-sessions {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding-left: 12px;
}

.session-item {
  display: flex;
  flex-direction: column;
  gap: 5px;
  width: 100%;
  padding: 9px 11px;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface);
  text-align: left;
  cursor: pointer;
  transition:
    background-color 0.14s ease,
    border-color 0.14s ease,
    box-shadow 0.14s ease;
}

.session-item:hover {
  border-color: var(--line-strong);
  background: var(--surface-subtle);
}

.session-item.active {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 3px 0 0 var(--accent);
}

.item-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.item-time {
  font-size: 11px;
  color: var(--muted);
  white-space: nowrap;
}

.item-title {
  font-size: 13px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--ink);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.item-title.untitled {
  color: var(--muted);
  font-weight: 500;
  font-style: italic;
}

.item-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 11.5px;
  color: var(--muted);
}

.item-model {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.item-stats {
  flex: none;
  font-weight: 600;
  color: var(--ink-2);
}

.sidebar-foot {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  border-top: 1px solid var(--line);
  background: var(--surface);
}

.size-select {
  width: 66px;
}

.main-canvas {
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  background: var(--bg);
}

.canvas-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  padding: 32px;
}

.empty-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  max-width: 420px;
  padding: 28px 32px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  text-align: center;
  box-shadow: var(--shadow-sm);
}

.empty-card h3 {
  font-size: 16px;
}

.empty-card p {
  margin: 0;
  font-size: 13px;
  color: var(--muted);
}

@media (max-width: 960px) {
  .workbench {
    grid-template-columns: minmax(0, 1fr);
    overflow: visible;
  }
  .sidebar {
    border-right: 0;
    border-bottom: 1px solid var(--line);
    max-height: 460px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .h-pill,
  .ws-head,
  .session-item {
    transition: none;
  }
}
</style>
