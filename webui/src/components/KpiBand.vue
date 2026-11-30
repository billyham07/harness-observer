<script setup lang="ts">
import { computed } from 'vue'
import type { QueryRow } from '@/api/types'
import { t } from '@/i18n'
import { exact, fmt, money, pct, ratioPct } from '@/lib/format'
import { SERIES } from '@/lib/palette'
import { costKnown, costPartial, costPriced } from '@/composables/usePricing'

const props = defineProps<{ row: QueryRow | null }>()

const r = computed<Partial<QueryRow>>(() => props.row ?? {})
const priced = computed(() => costPriced(props.row))
const known = computed(() => costKnown(props.row))
const partial = computed(() => costPartial(props.row))
const coverage = computed(() => Number(r.value.pricing_coverage_ratio || 0))

const totalTokens = computed(() => Number(r.value.observed_tokens || 0))
const bucketSegments = computed(() => {
  const total = totalTokens.value
  if (total <= 0) return []
  return SERIES.map((s) => {
    const val = Number(props.row?.[s.tokens] || 0)
    return {
      bucket: s.bucket,
      label: t(s.label),
      cssVar: s.cssVar,
      value: val,
      width: `${((val / total) * 100).toFixed(2)}%`,
    }
  }).filter((seg) => seg.value > 0)
})

const costSummary = computed(() => {
  if (!priced.value) return { value: '–', sub: t('kpi.estCost.none') }
  if (!known.value) return { value: '–', sub: t('kpi.estCost.unpriced') }
  return {
    value: money(r.value.estimated_api_cost_usd),
    sub: partial.value ? t('kpi.estCost.partial', { n: ratioPct(coverage.value) }) : t('kpi.estCost.sub'),
  }
})

const cacheHitRatio = computed(() => {
  const prompt = Number(r.value.prompt_tokens || 0)
  const read = Number(r.value.cache_read_tokens || 0)
  return prompt > 0 ? Math.min(1, read / prompt) : 0
})

const turnsPerSession = computed(() =>
  (Number(r.value.turns || 0) / Math.max(1, Number(r.value.sessions || 0))).toFixed(1),
)
</script>

<template>
  <section class="kpi-section" :aria-label="t('kpis.aria')">
    <div class="spotlight-grid">
      <article class="kpi-card tone-tokens">
        <div class="kpi-head">
          <span class="kpi-label">{{ t('kpi.observed') }}</span>
          <span class="kpi-pill num">{{ exact(r.turns) }} {{ t('kpi.turns') }}</span>
        </div>
        <div class="kpi-value num" :title="exact(r.observed_tokens)">{{ fmt(r.observed_tokens) }}</div>
        <div class="kpi-meta num">
          {{ t('kpi.freshInput') }} {{ fmt(r.input_tokens) }} · {{ t('kpi.output') }} {{ fmt(r.output_tokens) }}
        </div>
        <div class="kpi-bar" aria-hidden="true">
          <span
            v-for="seg in bucketSegments"
            :key="seg.bucket"
            :style="{ width: seg.width, background: `var(${seg.cssVar})` }"
            :title="`${seg.label}: ${exact(seg.value)}`"
          />
        </div>
      </article>

      <article class="kpi-card tone-cost" :class="{ partial }" :title="t('kpi.estCost.tip')">
        <div class="kpi-head">
          <span class="kpi-label">
            {{ t('kpi.estCost') }}<span v-if="partial" class="flag" aria-hidden="true">*</span>
          </span>
          <span v-if="priced" class="badge num" :class="partial ? 'badge-warn' : 'badge-accent'">
            {{ ratioPct(coverage) }}
          </span>
        </div>
        <div class="kpi-value num">{{ costSummary.value }}</div>
        <div class="kpi-meta">{{ costSummary.sub }}</div>
        <div
          v-if="priced"
          class="kpi-bar"
          role="meter"
          :aria-label="t('kpi.coverage')"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuenow="Math.round(coverage * 100)"
        >
          <span
            class="fill-cost"
            :style="{ width: `${Math.min(100, coverage * 100).toFixed(2)}%` }"
          />
        </div>
      </article>

      <article class="kpi-card tone-cache">
        <div class="kpi-head">
          <span class="kpi-label">{{ t('kpi.cacheHit') }}</span>
          <span class="kpi-pill num">{{ fmt(r.cache_read_tokens) }}</span>
        </div>
        <div class="kpi-value num">{{ pct(r.cache_read_tokens, r.prompt_tokens) }}</div>
        <div class="kpi-meta num">
          {{ t('series.write') }} {{ fmt(r.cache_write_tokens) }} · {{ t('kpi.reasoning') }} {{ fmt(r.reasoning_tokens) }}
        </div>
        <div class="kpi-bar" aria-hidden="true">
          <span
            class="fill-cache"
            :style="{ width: `${(cacheHitRatio * 100).toFixed(2)}%` }"
          />
        </div>
      </article>

      <article class="kpi-card tone-activity">
        <div class="kpi-head">
          <span class="kpi-label">{{ t('kpi.sessions') }}</span>
          <span
            v-if="Number(r.tool_errors || 0) > 0"
            class="badge badge-warn num"
          >
            {{ t('kpi.toolCalls.sub', { n: exact(r.tool_errors) }) }}
          </span>
        </div>
        <div class="kpi-value num">{{ exact(r.sessions) }}</div>
        <div class="kpi-meta num">
          {{ t('kpi.sessions.sub', { n: turnsPerSession }) }} · {{ t('kpi.toolCalls') }} {{ exact(r.tool_calls) }}
        </div>
        <div v-if="priced && Number(r.unpriced_tokens || 0) > 0" class="kpi-foot num">
          {{ t('summary.unpriced') }}: {{ fmt(r.unpriced_tokens) }}
        </div>
      </article>
    </div>
  </section>
</template>

<style scoped>
.spotlight-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}

.kpi-card {
  display: flex;
  flex-direction: column;
  background: var(--surface);
  border: 1px solid var(--line);
  border-top: 3px solid var(--accent);
  border-radius: var(--r-3);
  padding: 16px 18px;
  box-shadow: var(--shadow-sm);
}

.kpi-card.tone-tokens {
  border-top-color: var(--c-input);
}

.kpi-card.tone-cost {
  border-top-color: var(--accent);
}

.kpi-card.tone-cache {
  border-top-color: var(--c-read);
}

.kpi-card.tone-activity {
  border-top-color: var(--c-output);
}

.kpi-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 22px;
}

.kpi-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--muted);
}

.kpi-pill {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--muted);
}

.kpi-value {
  font-size: 26px;
  font-weight: 700;
  letter-spacing: -0.02em;
  line-height: 1.15;
  color: var(--ink);
  margin: 6px 0 4px;
}

.kpi-meta {
  font-size: 12px;
  color: var(--ink-2);
  line-height: 1.45;
}

.kpi-foot {
  margin-top: 8px;
  font-size: 11.5px;
  color: var(--warn);
}

.flag {
  margin-left: 2px;
  color: var(--warn);
}

.kpi-bar {
  height: 6px;
  border-radius: 999px;
  background: var(--surface-2);
  overflow: hidden;
  display: flex;
  margin-top: auto;
  padding-top: 0;
  margin-top: 12px;
}

.kpi-bar > span {
  display: block;
  height: 100%;
}

.fill-cost {
  background: var(--accent);
  border-radius: 999px;
}

.fill-cache {
  background: var(--c-read);
  border-radius: 999px;
}

@media (max-width: 1120px) {
  .spotlight-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .spotlight-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
