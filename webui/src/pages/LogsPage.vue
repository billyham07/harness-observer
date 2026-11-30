<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import { NDataTable, NInput, NPagination, NSelect } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import type { LogRow } from '@/api/types'
import { t } from '@/i18n'
import { UNKNOWN, exact, fmt, fmtTime, money, pct, shortId } from '@/lib/format'
import { harnessBadgeClass } from '@/lib/harness'
import Icon from '@/components/Icon.vue'
import LogDetailDrawer from '@/components/LogDetailDrawer.vue'
import { useLogs } from '@/composables/useLogs'
import {
  filterSignature,
  openSessionView,
  setLogsPage,
  setLogsPageSize,
  setLogsSession,
  state,
} from '@/composables/useQueryState'

const { page, loading, error, openRecord, load, openDrawer, closeDrawer, emptyMessage } = useLogs()

const request = computed(() => `${filterSignature.value}|${state.logsPage}|${state.logsPageSize}`)
watch(request, () => void load(), { immediate: true })

const sessionInput = ref(state.logsSession)
watch(
  () => state.logsSession,
  (v) => (sessionInput.value = v),
)

const rows = computed(() => page.value?.rows ?? [])
const openRow = computed<LogRow | null>(
  () => rows.value.find((r) => r.record_id === openRecord.value) ?? null,
)

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'local'

const count = computed(() =>
  page.value?.total
    ? t('logs.count', { n: exact(page.value.total), page: page.value.page, pages: page.value.pages })
    : '',
)

const pageSummary = computed(() => {
  let tokens = 0
  let prompt = 0
  let cacheRead = 0
  let tools = 0
  let toolErrors = 0
  let hasToolErrors = false
  let cost = 0
  let hasCost = false

  for (const r of rows.value) {
    tokens += Number(r.observed_tokens || 0)
    prompt += Number(r.prompt_tokens || 0)
    cacheRead += Number(r.cache_read_tokens || 0)
    tools += Number(r.tool_calls || 0)
    if (r.tool_errors !== null && r.tool_errors !== undefined) {
      toolErrors += Number(r.tool_errors)
      hasToolErrors = true
    }
    const c = r.estimated_cost?.estimated_api_cost_usd
    if (c !== null && c !== undefined) {
      cost += Number(c)
      hasCost = true
    }
  }
  return {
    tokens,
    cacheHit: pct(cacheRead, prompt),
    tools,
    toolErrors,
    hasToolErrors,
    cost,
    hasCost,
  }
})

const sizeOptions = [20, 50, 100].map((n) => ({ label: String(n), value: n }))

const textCell = (v: string | null | undefined) =>
  v === null || v === undefined || v === '' ? h('span', { class: 'unknown' }, UNKNOWN) : v
const numCell = (v: number) => h('span', { class: 'num' }, exact(v))
const optionalNum = (v: number | null | undefined, cls = 'num') =>
  v === null || v === undefined ? h('span', { class: 'unknown' }, UNKNOWN) : h('span', { class: cls }, exact(v))

const columns = computed<DataTableColumns<LogRow>>(() => [
  {
    title: t('logs.col.time'),
    key: 'timestamp',
    width: 172,
    render: (r) => h('span', { class: 'num', title: r.timestamp }, fmtTime(r.timestamp)),
  },
  {
    title: t('logs.col.harness'),
    key: 'harness',
    width: 140,
    render: (r) => h('span', { class: harnessBadgeClass(r.harness) }, r.harness),
  },
  { title: t('logs.col.model'), key: 'model', width: 186, render: (r) => textCell(r.model) },
  {
    title: t('logs.col.effort'),
    key: 'reasoning_effort',
    width: 96,
    render: (r) =>
      r.reasoning_effort
        ? h('span', { class: 'badge badge-accent' }, r.reasoning_effort)
        : h('span', { class: 'unknown' }, UNKNOWN),
  },
  {
    title: t('logs.col.project'),
    key: 'project',
    width: 158,
    ellipsis: { tooltip: false },
    render: (r) =>
      r.project === null || r.project === ''
        ? h('span', { class: 'unknown' }, UNKNOWN)
        : h('span', { title: r.cwd || r.project }, r.project),
  },
  {
    title: t('logs.col.event'),
    key: 'event_kind',
    width: 112,
    render: (r) => h('span', { class: 'badge' }, r.event_kind),
  },
  { title: t('logs.col.input'), key: 'input_tokens', width: 96, align: 'right', render: (r) => numCell(r.input_tokens) },
  {
    title: t('logs.col.cacheRead'),
    key: 'cache_read_tokens',
    width: 108,
    align: 'right',
    render: (r) => numCell(r.cache_read_tokens),
  },
  {
    title: t('logs.col.cacheWrite'),
    key: 'cache_write_tokens',
    width: 110,
    align: 'right',
    render: (r) => numCell(r.cache_write_tokens),
  },
  {
    title: t('logs.col.output'),
    key: 'output_tokens',
    width: 96,
    align: 'right',
    render: (r) => numCell(r.output_tokens),
  },
  {
    title: () => h('span', { title: t('logs.speed.hint') }, t('logs.col.speed')),
    key: 'est_output_tokens_per_second',
    width: 104,
    align: 'right',
    render: (r) =>
      r.est_output_tokens_per_second === null
        ? h('span', { class: 'unknown' }, UNKNOWN)
        : h('span', { class: 'num' }, r.est_output_tokens_per_second.toFixed(1)),
  },
  { title: t('logs.col.tools'), key: 'tool_calls', width: 80, align: 'right', render: (r) => numCell(r.tool_calls) },
  {
    title: t('logs.col.toolErrors'),
    key: 'tool_errors',
    width: 104,
    align: 'right',
    render: (r) => optionalNum(r.tool_errors, Number(r.tool_errors) > 0 ? 'num warn-text' : 'num'),
  },
  {
    title: t('logs.col.estCost'),
    key: 'estimated_cost',
    width: 120,
    align: 'right',
    render: (r) => {
      const value = r.estimated_cost?.estimated_api_cost_usd
      return value === null || value === undefined
        ? h('span', { class: 'unknown' }, UNKNOWN)
        : h('span', { class: 'num' }, money(value))
    },
  },
  {
    title: t('logs.col.sessionTitle'),
    key: 'session_title',
    width: 220,
    ellipsis: { tooltip: false },
    render: (r) =>
      r.session_title === null || r.session_title === ''
        ? h('span', { class: 'unknown' }, UNKNOWN)
        : h('span', { class: 'session-title', title: r.session_title }, r.session_title),
  },
  {
    title: t('logs.col.session'),
    key: 'session_id',
    width: 130,
    render: (r) => h('span', { class: 'code', title: r.session_id }, shortId(r.session_id)),
  },
])

const rowProps = (row: LogRow) => ({
  class: openRecord.value === row.record_id ? 'is-open' : '',
  style: 'cursor: pointer',
  onClick: () => openDrawer(row),
  tabindex: '0',
  onKeydown: (e: KeyboardEvent) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      openDrawer(row)
    }
  },
})

function commitSession() {
  if (sessionInput.value.trim() !== state.logsSession) setLogsSession(sessionInput.value)
}

function jumpToSession(sessionId: string) {
  closeDrawer()
  openSessionView(sessionId)
}
</script>

<template>
  <div class="logs">
    <header class="logs-head">
      <div>
        <h1>{{ t('nav.logs') }}</h1>
        <p>{{ t('logs.tz', { zone }) }}</p>
      </div>
      <span v-if="count" class="badge num">{{ count }}</span>
    </header>

    <div class="summary-grid">
      <article class="sum-card tone-events">
        <span class="sum-label">{{ t('logs.summary.events') }}</span>
        <span class="sum-val num">{{ exact(page?.total ?? 0) }}</span>
        <span class="sum-sub num">{{ t('logs.summary.pageSlice', { n: exact(rows.length) }) }}</span>
      </article>
      <article class="sum-card tone-tokens">
        <span class="sum-label">{{ t('logs.summary.pageTokens') }}</span>
        <span class="sum-val num" :title="exact(pageSummary.tokens)">{{ fmt(pageSummary.tokens) }}</span>
        <span class="sum-sub num">{{ t('kpi.cacheHit') }} {{ pageSummary.cacheHit }}</span>
      </article>
      <article class="sum-card tone-tools">
        <span class="sum-label">{{ t('logs.summary.pageTools') }}</span>
        <span class="sum-val num">{{ exact(pageSummary.tools) }}</span>
        <span class="sum-sub num" :class="{ warn: pageSummary.toolErrors > 0 }">
          {{
            pageSummary.hasToolErrors
              ? t('kpi.toolCalls.sub', { n: exact(pageSummary.toolErrors) })
              : `${t('logs.col.toolErrors')}: ${UNKNOWN}`
          }}
        </span>
      </article>
      <article class="sum-card tone-cost">
        <span class="sum-label">{{ t('logs.summary.pageCost') }}</span>
        <span class="sum-val num">{{ pageSummary.hasCost ? money(pageSummary.cost) : UNKNOWN }}</span>
        <span class="sum-sub">{{ t('kpi.estCost.sub') }}</span>
      </article>
    </div>

    <section class="panel table-card">
      <div class="toolbar">
        <label class="field id">
          <span class="eyebrow">{{ t('logs.id') }}</span>
          <NInput
            :value="sessionInput"
            size="small"
            clearable
            :placeholder="t('logs.id.ph')"
            @update:value="sessionInput = $event"
            @change="commitSession"
            @keyup.enter="commitSession"
            @clear="setLogsSession('')"
          >
            <template #prefix>
              <Icon name="search" class="search-ico" />
            </template>
          </NInput>
        </label>
        <label class="field size">
          <span class="eyebrow">{{ t('logs.pageSize') }}</span>
          <NSelect
            size="small"
            :value="state.logsPageSize"
            :options="sizeOptions"
            @update:value="setLogsPageSize($event as number)"
          />
        </label>
        <span class="muted num count">{{ count }}</span>
      </div>

      <div class="table-wrap table-panel">
        <NDataTable
          :columns="columns"
          :data="rows"
          :loading="loading"
          :row-key="(row: LogRow) => row.record_id"
          :row-props="rowProps"
          :bordered="false"
          :single-line="false"
          :scroll-x="1940"
          max-height="calc(100vh - 380px)"
          size="small"
        >
          <template #empty>
            <div class="empty">{{ error || emptyMessage(page) }}</div>
          </template>
        </NDataTable>
      </div>

      <div v-if="page && (page.pages > 1 || page.page > 1)" class="pager">
        <NPagination
          :page="page.page"
          :page-count="Math.max(1, page.pages)"
          :page-slot="7"
          @update:page="setLogsPage"
        />
        <span class="muted num">{{ t('logs.page', { page: page.page, pages: page.pages }) }}</span>
      </div>
    </section>

    <LogDetailDrawer
      :row="openRow"
      @close="closeDrawer"
      @open-session="jumpToSession"
    />
  </div>
</template>

<style scoped>
.logs {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-width: var(--container-max);
  margin: 0 auto;
  padding: 20px var(--gutter) 44px;
}

.logs-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
}

.logs-head h1 {
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ink);
}

.logs-head p {
  margin: 2px 0 0;
  font-size: 12.5px;
  color: var(--muted);
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.sum-card {
  display: flex;
  flex-direction: column;
  gap: 3px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-top: 3px solid var(--accent);
  border-radius: var(--r-3);
  padding: 13px 16px;
  box-shadow: var(--shadow-sm);
}

.sum-card.tone-events {
  border-top-color: var(--accent);
}

.sum-card.tone-tokens {
  border-top-color: var(--c-input);
}

.sum-card.tone-tools {
  border-top-color: var(--c-output);
}

.sum-card.tone-cost {
  border-top-color: var(--c-read);
}

.sum-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--muted);
}

.sum-val {
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ink);
}

.sum-sub {
  font-size: 11.5px;
  color: var(--muted);
}

.sum-sub.warn {
  color: var(--warn);
}

.table-card {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 10px 14px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.search-ico {
  width: 14px;
  height: 14px;
  color: var(--muted);
}

.id {
  width: 280px;
  max-width: 100%;
}

.size {
  width: 88px;
}

.count {
  margin-left: auto;
  padding-bottom: 5px;
  font-size: 12px;
}

.table-panel {
  overflow: hidden;
}

.table-panel :deep(.n-data-table-th),
.table-panel :deep(.n-data-table-td) {
  padding: 8px 12px;
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.table-panel :deep(.n-data-table-th) {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-2);
  border-bottom: 1px solid var(--line-strong);
}

.table-panel :deep(.is-open td) {
  background: var(--accent-soft);
}

.table-panel :deep(.warn-text) {
  color: var(--warn);
  font-weight: 700;
}

.table-panel :deep(.session-title) {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}

.pager {
  display: flex;
  align-items: center;
  gap: 14px;
}

@media (max-width: 1024px) {
  .summary-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .summary-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
