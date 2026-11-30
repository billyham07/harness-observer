<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, isAbort } from '@/api/client'
import type { LogPage, LogRow, SessionRow } from '@/api/types'
import { t } from '@/i18n'
import { UNKNOWN, dash, exact, fmt, fmtTime, money, pct, ratioPct } from '@/lib/format'
import { harnessBadgeClass } from '@/lib/harness'
import { Latest } from '@/lib/latest'
import { SERIES } from '@/lib/palette'
import { resumeCommand } from '@/lib/resume'
import { state } from '@/composables/useQueryState'
import Icon from './Icon.vue'
import LogDetailDrawer from './LogDetailDrawer.vue'
import SessionTranscript from './SessionTranscript.vue'

const props = defineProps<{ row: SessionRow }>()
const emit = defineEmits<{ (e: 'open-logs', sessionId: string): void }>()

type DetailTab = 'transcript' | 'turns' | 'meta'
const activeTab = ref<DetailTab>('transcript')

const copied = ref('')
async function copy(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = value
    setTimeout(() => {
      if (copied.value === value) copied.value = ''
    }, 1400)
  } catch {
    /* Clipboard unavailable: text remains selectable on screen. */
  }
}

const resume = computed(() => resumeCommand(props.row))

const bucketSegments = computed(() => {
  const r = props.row
  const total = Number(r.observed_tokens || 0)
  if (total <= 0) return []
  return SERIES.map((s) => {
    const val = Number(r[s.tokens] || 0)
    return {
      bucket: s.bucket,
      label: t(s.label),
      cssVar: s.cssVar,
      value: val,
      width: `${((val / total) * 100).toFixed(2)}%`,
    }
  }).filter((seg) => seg.value > 0)
})

const cacheHit = computed(() => pct(props.row.cache_read_tokens, props.row.prompt_tokens))

// Version-checked, abortable loader for the selected session's turn timeline.
const turnsPage = ref<LogPage | null>(null)
const turnsLoading = ref(false)
const turnsError = ref('')
const openTurn = ref<LogRow | null>(null)
const latest = new Latest()

async function loadTurns(row: SessionRow) {
  const { id, signal } = latest.begin()
  turnsLoading.value = true
  turnsError.value = ''
  openTurn.value = null
  try {
    const params = new URLSearchParams()
    if (state.from) params.set('from', state.from)
    if (state.to) params.set('to', state.to)
    params.set('harness', row.harness)
    params.set('session', row.session_id)
    const res = await api.logs(params, { page: 1, page_size: 100, dir: 'asc' }, signal)
    if (!latest.isCurrent(id)) return
    turnsPage.value = res
  } catch (err) {
    if (isAbort(err) || !latest.isCurrent(id)) return
    turnsPage.value = null
    turnsError.value = (err as Error).message
  } finally {
    if (latest.isCurrent(id)) turnsLoading.value = false
  }
}

watch(
  () => `${props.row.harness}\0${props.row.session_id}\0${state.from}\0${state.to}`,
  () => void loadTurns(props.row),
  { immediate: true },
)

interface Entry {
  label: string
  value: string
  copy?: string | null
}

const optional = (v: number | null | undefined) => (v === null || v === undefined ? UNKNOWN : exact(v))
const optionalMoney = (v: number | null | undefined) => (v === null || v === undefined ? UNKNOWN : money(v))

const contextEntries = computed<Entry[]>(() => {
  const r = props.row
  return [
    { label: t('logs.col.harness'), value: r.harness },
    { label: t('facet.client'), value: dash(r.client) },
    { label: t('facet.provider'), value: dash(r.provider) },
    { label: t('logs.col.model'), value: dash(r.model) },
    { label: t('logs.col.effort'), value: dash(r.reasoning_effort) },
    { label: t('logs.col.project'), value: dash(r.project) },
    { label: t('logs.cwd'), value: dash(r.cwd), copy: r.cwd },
    { label: t('logs.gitBranch'), value: dash(r.git_branch), copy: r.git_branch },
    { label: 'session_id', value: r.session_id, copy: r.session_id },
    { label: t('logs.sourceFile'), value: dash(r.source_file), copy: r.source_file || null },
  ]
})

const summaryEntries = computed<Entry[]>(() => {
  const r = props.row
  return [
    { label: t('sessions.firstSeen'), value: fmtTime(r.first_seen) },
    { label: t('sessions.lastSeen'), value: fmtTime(r.last_seen) },
    { label: t('sessions.col.turns'), value: exact(r.turns) },
    { label: t('logs.col.input'), value: exact(r.input_tokens) },
    { label: t('logs.col.cacheRead'), value: exact(r.cache_read_tokens) },
    { label: t('logs.col.cacheWrite'), value: exact(r.cache_write_tokens) },
    { label: t('logs.col.output'), value: exact(r.output_tokens) },
    { label: t('kpi.reasoning'), value: exact(r.reasoning_tokens) },
    { label: t('col.observed'), value: exact(r.observed_tokens) },
    { label: t('logs.col.tools'), value: exact(r.tool_calls) },
    { label: t('logs.col.toolErrors'), value: optional(r.tool_errors) },
    { label: t('logs.reported'), value: optionalMoney(r.reported_cost_usd) },
    { label: t('logs.col.estCost'), value: optionalMoney(r.estimated_api_cost_usd ?? null) },
    {
      label: t('col.coverage'),
      value:
        r.pricing_coverage_ratio === null || r.pricing_coverage_ratio === undefined
          ? UNKNOWN
          : ratioPct(r.pricing_coverage_ratio),
    },
  ]
})
</script>

<template>
  <div class="detail-pane">
    <header class="session-hero">
      <div class="hero-main">
        <div class="badges">
          <span :class="harnessBadgeClass(row.harness)">{{ row.harness }}</span>
          <span v-if="row.model" class="badge">{{ row.model }}</span>
          <span v-if="row.reasoning_effort" class="badge badge-accent">{{ row.reasoning_effort }}</span>
          <span v-if="row.git_branch" class="badge code">
            <Icon name="branch" class="mini-ico" />{{ row.git_branch }}
          </span>
        </div>

        <h2 v-if="row.session_title" class="session-title">{{ row.session_title }}</h2>
        <h2 v-else class="session-title untitled">{{ t('sessions.untitled') }}</h2>

        <div class="sub-meta">
          <span v-if="row.cwd" class="cwd code" :title="row.cwd">
            <Icon name="folder" class="mini-ico" />
            <span class="cwd-text">{{ row.cwd }}</span>
            <button type="button" class="inline-copy" :title="t('logs.copy')" @click="copy(row.cwd)">
              <Icon :name="copied === row.cwd ? 'check' : 'copy'" class="mini-ico" />
            </button>
          </span>
          <span class="sep">·</span>
          <span class="num muted">{{ fmtTime(row.first_seen) }} → {{ fmtTime(row.last_seen) }}</span>
        </div>
      </div>

      <div class="hero-actions">
        <button
          v-if="resume"
          type="button"
          class="btn btn-sm btn-primary"
          :title="resume.withDir || resume.command"
          @click="copy(resume.withDir || resume.command)"
        >
          <Icon :name="copied === (resume.withDir || resume.command) ? 'check' : 'terminal'" class="mini-ico" />
          {{ copied === (resume.withDir || resume.command) ? t('logs.copied') : t('sessions.action.resume') }}
        </button>
        <button type="button" class="btn btn-sm" @click="emit('open-logs', row.session_id)">
          <Icon name="external" class="mini-ico" />
          {{ t('sessions.openLogs') }}
        </button>
      </div>
    </header>

    <div v-if="resume" class="resume-bar">
      <div class="resume-item">
        <span class="resume-label">{{ t('sessions.resume.cmd') }}</span>
        <code class="resume-code">{{ resume.command }}</code>
        <button type="button" class="btn btn-sm btn-ghost" @click="copy(resume.command)">
          {{ copied === resume.command ? t('logs.copied') : t('logs.copy') }}
        </button>
      </div>
      <div v-if="resume.withDir" class="resume-item">
        <span class="resume-label">{{ t('sessions.resume.withDir') }}</span>
        <code class="resume-code">{{ resume.withDir }}</code>
        <button type="button" class="btn btn-sm btn-ghost" @click="copy(resume.withDir)">
          {{ copied === resume.withDir ? t('logs.copied') : t('logs.copy') }}
        </button>
      </div>
    </div>

    <div class="kpi-strip">
      <div class="mini-kpi">
        <span class="mini-label">{{ t('kpi.observed') }}</span>
        <span class="mini-val num" :title="exact(row.observed_tokens)">{{ fmt(row.observed_tokens) }}</span>
        <div class="mini-bar" aria-hidden="true">
          <span
            v-for="seg in bucketSegments"
            :key="seg.bucket"
            :style="{ width: seg.width, background: `var(${seg.cssVar})` }"
            :title="`${seg.label}: ${exact(seg.value)}`"
          />
        </div>
      </div>

      <div class="mini-kpi">
        <span class="mini-label">{{ t('kpi.estCost') }}</span>
        <span class="mini-val num">
          {{
            row.estimated_api_cost_usd === null || row.estimated_api_cost_usd === undefined
              ? UNKNOWN
              : money(row.estimated_api_cost_usd)
          }}
        </span>
        <span class="mini-sub num">
          {{
            row.pricing_coverage_ratio === null || row.pricing_coverage_ratio === undefined
              ? t('kpi.estCost.none')
              : `${t('col.coverage')} ${ratioPct(row.pricing_coverage_ratio)}`
          }}
        </span>
      </div>

      <div class="mini-kpi">
        <span class="mini-label">{{ t('kpi.cacheHit') }}</span>
        <span class="mini-val num">{{ cacheHit }}</span>
        <span class="mini-sub num">
          {{ t('logs.col.input') }} {{ fmt(row.input_tokens) }} · {{ t('logs.col.output') }} {{ fmt(row.output_tokens) }}
        </span>
      </div>

      <div class="mini-kpi">
        <span class="mini-label">{{ t('sessions.col.turns') }} / {{ t('kpi.toolCalls') }}</span>
        <span class="mini-val num">{{ exact(row.turns) }} / {{ exact(row.tool_calls) }}</span>
        <span class="mini-sub num" :class="{ warn: Number(row.tool_errors || 0) > 0 }">
          {{
            row.tool_errors === null || row.tool_errors === undefined
              ? t('logs.col.toolErrors') + ': ' + UNKNOWN
              : t('kpi.toolCalls.sub', { n: exact(row.tool_errors) })
          }}
        </span>
      </div>
    </div>

    <div class="pane-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="btn btn-sm"
        :class="{ 'btn-active': activeTab === 'transcript' }"
        :aria-selected="activeTab === 'transcript'"
        @click="activeTab = 'transcript'"
      >
        {{ t('sessions.tab.transcript') }}
      </button>
      <button
        type="button"
        role="tab"
        class="btn btn-sm"
        :class="{ 'btn-active': activeTab === 'turns' }"
        :aria-selected="activeTab === 'turns'"
        @click="activeTab = 'turns'"
      >
        {{ t('sessions.tab.turns') }}
        <span class="tab-count num">{{ exact(turnsPage?.total ?? row.turns) }}</span>
      </button>
      <button
        type="button"
        role="tab"
        class="btn btn-sm"
        :class="{ 'btn-active': activeTab === 'meta' }"
        :aria-selected="activeTab === 'meta'"
        @click="activeTab = 'meta'"
      >
        {{ t('sessions.tab.meta') }}
      </button>
    </div>

    <section v-if="activeTab === 'transcript'" class="tab-body">
      <SessionTranscript
        :harness="row.harness"
        :session-id="row.session_id"
        :source-file="row.source_file"
      />
    </section>

    <section v-else-if="activeTab === 'turns'" class="tab-body">
      <div v-if="turnsLoading" class="empty">{{ t('sessions.turns.loading') }}</div>
      <div v-else-if="turnsError" class="empty warn">{{ turnsError }}</div>
      <div v-else-if="!turnsPage?.rows?.length" class="empty">{{ t('sessions.turns.empty') }}</div>
      <template v-else>
        <div class="turns-meta">
          <span class="muted num">
            {{ t('sessions.turns.showing', { shown: exact(turnsPage.rows.length), total: exact(turnsPage.total) }) }}
          </span>
          <button
            v-if="turnsPage.has_more"
            type="button"
            class="btn btn-sm btn-ghost"
            @click="emit('open-logs', row.session_id)"
          >
            {{ t('sessions.turns.more') }}
          </button>
        </div>

        <div class="table-wrap">
          <table class="grid turns-table">
            <thead>
              <tr>
                <th class="text">#</th>
                <th class="text">{{ t('logs.col.time') }}</th>
                <th class="text">{{ t('logs.col.model') }}</th>
                <th class="text">{{ t('logs.col.event') }}</th>
                <th>{{ t('logs.col.input') }}</th>
                <th>{{ t('logs.col.cacheRead') }}</th>
                <th>{{ t('logs.col.output') }}</th>
                <th>{{ t('logs.col.speed') }}</th>
                <th>{{ t('logs.col.tools') }}</th>
                <th>{{ t('logs.col.estCost') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="(turn, idx) in turnsPage.rows"
                :key="turn.record_id"
                class="turn-row"
                :class="{ selected: openTurn?.record_id === turn.record_id }"
                @click="openTurn = turn"
              >
                <td class="text num muted">{{ idx + 1 }}</td>
                <td class="text num" :title="turn.timestamp">{{ fmtTime(turn.timestamp) }}</td>
                <td class="text">
                  <span v-if="turn.model">{{ turn.model }}</span>
                  <span v-else class="unknown">{{ UNKNOWN }}</span>
                  <span v-if="turn.reasoning_effort" class="effort-pill">{{ turn.reasoning_effort }}</span>
                </td>
                <td class="text">
                  <span class="badge">{{ turn.event_kind }}</span>
                </td>
                <td class="num">{{ exact(turn.input_tokens) }}</td>
                <td class="num">{{ exact(turn.cache_read_tokens) }}</td>
                <td class="num">{{ exact(turn.output_tokens) }}</td>
                <td class="num">
                  <span v-if="turn.est_output_tokens_per_second !== null">{{
                    turn.est_output_tokens_per_second.toFixed(1)
                  }}</span>
                  <span v-else class="unknown">{{ UNKNOWN }}</span>
                </td>
                <td class="num">
                  <span>{{ exact(turn.tool_calls) }}</span>
                  <span v-if="Number(turn.tool_errors || 0) > 0" class="err-pill">
                    !{{ exact(turn.tool_errors) }}
                  </span>
                </td>
                <td class="num">
                  <span v-if="turn.estimated_cost?.estimated_api_cost_usd != null">
                    {{ money(turn.estimated_cost.estimated_api_cost_usd) }}
                  </span>
                  <span v-else class="unknown">{{ UNKNOWN }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </section>

    <section v-else class="tab-body meta-grid">
      <article class="meta-card">
        <h3>{{ t('sessions.sec.context') }}</h3>
        <dl class="kv">
          <template v-for="entry in contextEntries" :key="entry.label">
            <dt>{{ entry.label }}</dt>
            <dd>
              <span :class="[entry.copy ? 'code' : '', { unknown: entry.value === UNKNOWN }]">{{ entry.value }}</span>
              <button v-if="entry.copy" type="button" class="btn btn-sm btn-ghost copy-btn" @click="copy(entry.copy)">
                {{ copied === entry.copy ? t('logs.copied') : t('logs.copy') }}
              </button>
            </dd>
          </template>
        </dl>
      </article>

      <article class="meta-card">
        <h3>{{ t('sessions.sec.summary') }}</h3>
        <dl class="kv">
          <template v-for="entry in summaryEntries" :key="entry.label">
            <dt>{{ entry.label }}</dt>
            <dd>
              <span class="num" :class="{ unknown: entry.value === UNKNOWN }">{{ entry.value }}</span>
            </dd>
          </template>
        </dl>
      </article>
    </section>

    <LogDetailDrawer :row="openTurn" @close="openTurn = null" />
  </div>
</template>

<style scoped>
.detail-pane {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 20px 24px 36px;
  min-width: 0;
}

.session-hero {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 16px;
  flex-wrap: wrap;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 18px 20px;
  box-shadow: var(--shadow-sm);
}

.hero-main {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.session-title {
  font-size: 18px;
  font-weight: 700;
  line-height: 1.35;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.session-title.untitled {
  color: var(--muted);
  font-style: italic;
  font-weight: 500;
}

.sub-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  font-size: 12px;
  color: var(--muted);
}

.cwd {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  color: var(--ink-2);
}

.cwd-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 460px;
}

.inline-copy {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: var(--r-1);
  background: transparent;
  color: var(--muted);
  cursor: pointer;
}

.inline-copy:hover {
  background: var(--surface-2);
  color: var(--accent);
}

.mini-ico {
  width: 13px;
  height: 13px;
}

.sep {
  color: var(--faint);
}

.hero-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.resume-bar {
  display: flex;
  flex-direction: column;
  gap: 6px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 12px 16px;
}

.resume-item {
  display: grid;
  grid-template-columns: 76px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
}

.resume-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--muted);
}

.resume-code {
  padding: 5px 10px;
  border: 1px solid var(--line);
  border-radius: var(--r-1);
  background: var(--surface-2);
  font-family: var(--mono);
  font-size: 12px;
  color: var(--ink);
  overflow-x: auto;
  white-space: nowrap;
}

.kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.mini-kpi {
  display: flex;
  flex-direction: column;
  gap: 4px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 12px 14px;
  box-shadow: var(--shadow-sm);
}

.mini-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--muted);
}

.mini-val {
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ink);
}

.mini-sub {
  font-size: 11.5px;
  color: var(--muted);
}

.mini-bar {
  display: flex;
  height: 5px;
  border-radius: 999px;
  background: var(--surface-2);
  overflow: hidden;
  margin-top: 4px;
}

.mini-bar > span {
  display: block;
  height: 100%;
}

.warn {
  color: var(--warn);
}

.pane-tabs {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.tab-count {
  padding: 0 6px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.22);
  font-size: 11px;
}

.tab-body {
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 16px 18px;
  box-shadow: var(--shadow-sm);
}

.turns-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
  font-size: 12px;
}

.turn-row {
  cursor: pointer;
}

.turn-row.selected td {
  background: var(--accent-soft);
}

.effort-pill {
  margin-left: 6px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 11px;
  font-weight: 600;
}

.err-pill {
  margin-left: 5px;
  padding: 1px 5px;
  border-radius: 999px;
  background: var(--error-soft);
  color: var(--error);
  font-size: 11px;
  font-weight: 700;
}

.meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  padding: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
}

.meta-card {
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 16px 18px;
  box-shadow: var(--shadow-sm);
}

.meta-card h3 {
  margin: 0 0 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--line);
  font-size: 13.5px;
  color: var(--ink);
}

.kv {
  display: grid;
  grid-template-columns: 112px minmax(0, 1fr);
  gap: 7px 12px;
  margin: 0;
  font-size: 12.5px;
}

.kv dt {
  color: var(--muted);
}

.kv dd {
  display: flex;
  align-items: baseline;
  gap: 6px;
  margin: 0;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.copy-btn {
  height: 22px;
  padding: 0 6px;
  font-size: 11px;
}

@media (max-width: 1160px) {
  .kpi-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .meta-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 640px) {
  .detail-pane {
    padding: 14px 16px 28px;
  }
  .resume-item {
    grid-template-columns: minmax(0, 1fr);
  }
  .kpi-strip {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
