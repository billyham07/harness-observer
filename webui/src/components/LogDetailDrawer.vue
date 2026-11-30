<script setup lang="ts">
import { computed, ref } from 'vue'
import { NDrawer, NDrawerContent } from 'naive-ui'
import type { LogRow } from '@/api/types'
import { t } from '@/i18n'
import { UNKNOWN, dash, exact, fmt, fmtTime, money, ratioPct } from '@/lib/format'
import { harnessBadgeClass } from '@/lib/harness'
import { SERIES } from '@/lib/palette'
import Icon from './Icon.vue'

const props = defineProps<{ row: LogRow | null }>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'open-session', sessionId: string): void
}>()

const copied = ref('')

async function copy(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = value
    setTimeout(() => {
      if (copied.value === value) copied.value = ''
    }, 1200)
  } catch {
    /* Clipboard denied: the value is on screen and selectable anyway. */
  }
}

interface Entry {
  label: string
  value: string
  copy?: string | null
}

const optional = (v: number | null | undefined) => (v === null || v === undefined ? UNKNOWN : exact(v))
const optionalMoney = (v: number | null | undefined) => (v === null || v === undefined ? UNKNOWN : money(v))

const bucketSegments = computed(() => {
  const r = props.row
  if (!r || !r.observed_tokens) return []
  const total = Number(r.observed_tokens)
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

const sections = computed<{ title: string; entries: Entry[] }[]>(() => {
  const row = props.row
  if (!row) return []
  const cost = row.estimated_cost
  return [
    {
      title: t('logs.sec.identity'),
      entries: [
        { label: t('logs.col.time'), value: fmtTime(row.timestamp) },
        { label: t('logs.col.harness'), value: row.harness },
        { label: t('facet.client'), value: dash(row.client) },
        { label: t('facet.provider'), value: dash(row.provider) },
        { label: t('logs.col.model'), value: dash(row.model) },
        { label: t('logs.col.effort'), value: dash(row.reasoning_effort) },
        { label: t('logs.col.sessionTitle'), value: dash(row.session_title), copy: row.session_title },
        { label: t('logs.col.project'), value: dash(row.project) },
        { label: t('logs.cwd'), value: dash(row.cwd), copy: row.cwd },
        { label: t('logs.gitBranch'), value: dash(row.git_branch), copy: row.git_branch },
        { label: t('logs.col.event'), value: row.event_kind },
        { label: 'session_id', value: row.session_id, copy: row.session_id },
        { label: 'turn_id', value: dash(row.turn_id), copy: row.turn_id },
        { label: 'record_id', value: row.record_id, copy: row.record_id },
      ],
    },
    {
      title: t('logs.sec.usage'),
      entries: [
        { label: t('logs.col.input'), value: exact(row.input_tokens) },
        { label: t('logs.col.cacheRead'), value: exact(row.cache_read_tokens) },
        { label: t('logs.col.cacheWrite'), value: exact(row.cache_write_tokens) },
        { label: t('logs.col.output'), value: exact(row.output_tokens) },
        { label: t('kpi.reasoning'), value: exact(row.reasoning_tokens) },
        { label: 'prompt', value: exact(row.prompt_tokens) },
        { label: t('col.observed'), value: exact(row.observed_tokens) },
        {
          label: t('logs.col.speed'),
          value:
            row.est_output_tokens_per_second === null ? UNKNOWN : row.est_output_tokens_per_second.toFixed(1),
        },
        { label: t('logs.interval'), value: optional(row.interval_ms) },
        { label: t('facet.semantics'), value: row.usage_semantics },
        { label: t('facet.basis'), value: row.usage_basis },
      ],
    },
    {
      title: t('logs.sec.tools'),
      entries: [
        { label: t('logs.col.tools'), value: exact(row.tool_calls) },
        { label: t('logs.col.toolErrors'), value: optional(row.tool_errors) },
        { label: t('logs.evidence'), value: row.tool_error_evidence || UNKNOWN },
      ],
    },
    {
      title: t('logs.sec.cost'),
      entries: [
        { label: t('logs.reported'), value: optionalMoney(row.reported_cost_usd) },
        { label: t('logs.col.estCost'), value: optionalMoney(cost?.estimated_api_cost_usd ?? null) },
        { label: t('col.coverage'), value: cost ? ratioPct(cost.pricing_coverage_ratio) : UNKNOWN },
        {
          label: t('logs.match'),
          value: cost
            ? dash(cost.match_rule) + (cost.canonical_model ? ` · ${cost.canonical_model}` : '')
            : UNKNOWN,
        },
      ],
    },
    {
      title: t('logs.sec.evidence'),
      entries: [
        { label: t('logs.sourceFile'), value: row.source_file, copy: row.source_file },
        { label: t('logs.sourceLine'), value: String(row.source_line) },
      ],
    },
  ]
})
</script>

<template>
  <NDrawer :show="!!row" :width="460" placement="right" @update:show="!$event && emit('close')">
    <NDrawerContent :title="t('logs.detail')" closable>
      <div v-if="row" class="detail">
        <header class="drawer-hero">
          <div class="hero-badges">
            <span :class="harnessBadgeClass(row.harness)">{{ row.harness }}</span>
            <span v-if="row.model" class="badge">{{ row.model }}</span>
            <span v-if="row.reasoning_effort" class="badge badge-accent">{{ row.reasoning_effort }}</span>
          </div>
          <div v-if="row.session_title" class="drawer-title">{{ row.session_title }}</div>
          <div class="drawer-sub num">
            <span>{{ fmtTime(row.timestamp) }}</span>
            <span>·</span>
            <span>{{ fmt(row.observed_tokens) }} tokens</span>
            <template v-if="row.estimated_cost?.estimated_api_cost_usd != null">
              <span>·</span>
              <span>{{ money(row.estimated_cost.estimated_api_cost_usd) }}</span>
            </template>
          </div>
          <div v-if="bucketSegments.length" class="drawer-bar" aria-hidden="true">
            <span
              v-for="seg in bucketSegments"
              :key="seg.bucket"
              :style="{ width: seg.width, background: `var(${seg.cssVar})` }"
              :title="`${seg.label}: ${exact(seg.value)}`"
            />
          </div>
          <div class="drawer-actions">
            <button type="button" class="btn btn-sm" @click="emit('open-session', row.session_id)">
              <Icon name="external" class="mini-ico" />
              {{ t('logs.openSession') }}
            </button>
          </div>
        </header>

        <section v-for="section in sections" :key="section.title" class="sec-card">
          <h3>{{ section.title }}</h3>
          <dl class="kv">
            <template v-for="entry in section.entries" :key="entry.label">
              <dt>{{ entry.label }}</dt>
              <dd>
                <span :class="[entry.copy ? 'code' : 'num', { unknown: entry.value === '—' }]">{{ entry.value }}</span>
                <button
                  v-if="entry.copy"
                  type="button"
                  class="btn btn-sm btn-ghost copy"
                  @click="copy(entry.copy)"
                >
                  {{ copied === entry.copy ? t('logs.copied') : t('logs.copy') }}
                </button>
              </dd>
            </template>
          </dl>
        </section>
      </div>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.detail {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.drawer-hero {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 14px 16px;
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  background: var(--surface-subtle);
}

.hero-badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.drawer-title {
  font-size: 14.5px;
  font-weight: 700;
  color: var(--ink);
  line-height: 1.35;
  overflow-wrap: anywhere;
}

.drawer-sub {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12px;
  color: var(--muted);
}

.drawer-bar {
  display: flex;
  height: 6px;
  border-radius: 999px;
  background: var(--surface-2);
  overflow: hidden;
}

.drawer-bar > span {
  display: block;
  height: 100%;
}

.drawer-actions {
  display: flex;
  gap: 8px;
  margin-top: 2px;
}

.mini-ico {
  width: 13px;
  height: 13px;
}

.sec-card {
  padding: 12px 14px;
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  background: var(--surface);
}

h3 {
  margin: 0 0 10px;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--line);
  font-size: 12.5px;
  font-weight: 700;
  color: var(--ink);
}

.kv {
  display: grid;
  grid-template-columns: 112px minmax(0, 1fr);
  gap: 6px 12px;
  margin: 0;
  font-size: 12.5px;
}

.kv dt {
  color: var(--muted);
  overflow-wrap: anywhere;
}

.kv dd {
  display: flex;
  align-items: baseline;
  gap: 6px;
  margin: 0;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.copy {
  flex: none;
  height: 22px;
  padding: 0 6px;
  font-size: 11px;
}
</style>
