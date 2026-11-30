<script setup lang="ts">
import { computed, watch } from 'vue'
import type { BucketName } from '@/api/types'
import { t, type StringKey } from '@/i18n'
import { exact, shortDate } from '@/lib/format'
import { PRESETS, presetRange } from '@/lib/time'
import TokenTimeline from '@/charts/TokenTimeline.vue'
import AggregateTable from '@/components/AggregateTable.vue'
import BreakdownTabs, { type Breakdown } from '@/components/BreakdownTabs.vue'
import Icon from '@/components/Icon.vue'
import IngestPanel from '@/components/IngestPanel.vue'
import KpiBand from '@/components/KpiBand.vue'
import PricingPanel from '@/components/PricingPanel.vue'
import TurnAnatomy from '@/components/TurnAnatomy.vue'
import { useOverview } from '@/composables/useOverview'
import { filterSignature, setBucket, setRange, state } from '@/composables/useQueryState'
import { useRefresh } from '@/composables/useRefresh'

const { data, loading, loaded, load } = useOverview()
const { scanning, scanNow } = useRefresh()

watch(filterSignature, () => void load(), { immediate: true })

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'local'

const rangeLabel = computed(() => {
  if (!state.from && !state.to) return t('range.value.all')
  const preset = PRESETS.find((p) => p.key === state.preset)
  if (preset && preset.key !== 'all') return t(preset.label)
  const from = state.from ? shortDate(state.from) : t('range.value.start')
  const to = state.to ? shortDate(state.to) : t('range.value.now')
  return `${from} → ${to}`
})

const heroMeta = computed(() => {
  const harnesses = data.value.harness.length
  const models = data.value.models.length
  const projects = data.value.projects.length
  if (harnesses || models || projects) {
    return t('hero.meta', {
      range: rangeLabel.value,
      harnesses: exact(harnesses),
      models: exact(models),
      projects: exact(projects),
    })
  }
  return t('hero.metaEmpty', { range: rangeLabel.value, zone })
})

const quickRanges: { key: string; label: StringKey }[] = [
  { key: '7d', label: 'range.7d' },
  { key: '30d', label: 'range.30d' },
  { key: 'all', label: 'range.all' },
]

function pickRange(key: string) {
  if (key === 'all') {
    setRange('', '', 'all')
    return
  }
  const span = presetRange(key)
  setRange(span.from, span.to, key)
}

const bucketChoices: { value: '' | BucketName; label: StringKey }[] = [
  { value: '', label: 'bucket.auto' },
  { value: 'hour', label: 'bucket.hour' },
  { value: 'day', label: 'bucket.day' },
  { value: 'week', label: 'bucket.week' },
  { value: 'month', label: 'bucket.month' },
]

const bucketNote = computed(() =>
  t('bucket.per', { bucket: t(`bucket.name.${data.value.bucket}` as 'bucket.name.day') }),
)

const breakdowns = computed<Breakdown[]>(() => [
  { key: 'harness', label: 'panel.byHarness', dims: ['harness'], rows: data.value.harness },
  { key: 'model', label: 'panel.byModel', dims: ['model'], rows: data.value.models },
  { key: 'project', label: 'panel.byProject', dims: ['project'], rows: data.value.projects },
  { key: 'client', label: 'panel.byClient', dims: ['client'], rows: data.value.clients },
  { key: 'basis', label: 'panel.basis', dims: ['basis', 'semantics'], rows: data.value.basis },
])
</script>

<template>
  <div class="overview" :class="{ busy: loading && !loaded }">
    <section class="hero">
      <div class="hero-top">
        <div class="hero-copy">
          <h1>{{ t('hero.title') }}</h1>
          <div class="hero-meta num">{{ heroMeta }}</div>
        </div>
        <div class="hero-actions">
          <div class="hero-pills">
            <button
              v-for="r in quickRanges"
              :key="r.key"
              type="button"
              class="btn btn-sm btn-hero"
              :class="{ active: state.preset === r.key }"
              @click="pickRange(r.key)"
            >
              {{ t(r.label) }}
            </button>
          </div>
          <button type="button" class="btn btn-sm btn-hero" :disabled="scanning" @click="scanNow()">
            <Icon name="scan" :class="{ spinning: scanning }" />
            {{ scanning ? t('scan.running') : t('scan.now') }}
          </button>
        </div>
      </div>
    </section>

    <KpiBand :row="data.totals" />

    <section class="panel">
      <div class="panel-head">
        <div class="head-title">
          <h2>{{ t('panel.timeline') }}</h2>
          <span class="muted">{{ bucketNote }}</span>
        </div>
        <div class="bucket-bar">
          <button
            v-for="b in bucketChoices"
            :key="b.value || 'auto'"
            type="button"
            class="btn btn-sm"
            :class="{ 'btn-active': state.bucket === b.value }"
            @click="setBucket(b.value)"
          >
            {{ t(b.label) }}
          </button>
        </div>
      </div>
      <TokenTimeline :rows="data.timeline" :bucket="data.bucket" />
    </section>

    <TurnAnatomy :row="data.totals" />

    <BreakdownTabs :breakdowns="breakdowns" />

    <section class="panel">
      <div class="panel-head">
        <div class="head-title">
          <h2>{{ t('panel.tuples') }}</h2>
          <span class="muted">{{ t('panel.tuples.sub') }}</span>
        </div>
        <span class="badge num">{{ t('panel.rows', { n: exact(data.tuples.length) }) }}</span>
      </div>
      <AggregateTable :dims="['harness', 'model', 'effort']" :rows="data.tuples" />
    </section>

    <PricingPanel @saved="load" />

    <IngestPanel />
  </div>
</template>

<style scoped>
.overview {
  display: flex;
  flex-direction: column;
  gap: 20px;
  max-width: var(--container-max);
  margin: 0 auto;
  padding: 20px var(--gutter) 56px;
}

.busy {
  opacity: 0.6;
}

.hero {
  background: var(--hero-bg);
  color: var(--hero-ink);
  border-radius: var(--r-4);
  padding: 24px 28px;
  box-shadow: var(--shadow-md);
}

.hero-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px 24px;
  flex-wrap: wrap;
}

.hero-copy h1 {
  margin: 0 0 6px;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--hero-ink);
}

.hero-meta {
  color: var(--hero-muted);
  font-size: 13px;
}

.hero-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.hero-pills {
  display: inline-flex;
  gap: 4px;
}

.btn-hero.active {
  background: rgba(255, 255, 255, 0.28);
  border-color: rgba(255, 255, 255, 0.55);
}

.head-title {
  display: flex;
  align-items: baseline;
  gap: 10px;
  flex-wrap: wrap;
}

.bucket-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.spinning {
  animation: spin 0.9s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 640px) {
  .hero {
    padding: 18px 20px;
  }
  .hero-copy h1 {
    font-size: 19px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .spinning {
    animation: none;
  }
}
</style>
