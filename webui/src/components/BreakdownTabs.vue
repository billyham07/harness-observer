<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { QueryRow } from '@/api/types'
import { t, type StringKey } from '@/i18n'
import { exact } from '@/lib/format'
import AggregateTable from './AggregateTable.vue'

export interface Breakdown {
  key: string
  label: StringKey
  dims: string[]
  rows: QueryRow[]
}

const props = defineProps<{ breakdowns: Breakdown[] }>()

const active = ref(props.breakdowns[0]?.key ?? '')
const current = computed(
  () => props.breakdowns.find((b) => b.key === active.value) ?? props.breakdowns[0],
)

watch(
  () => props.breakdowns.map((b) => b.key).join('|'),
  () => {
    if (!props.breakdowns.some((b) => b.key === active.value)) {
      active.value = props.breakdowns[0]?.key ?? ''
    }
  },
)

const tabs = ref<HTMLButtonElement[]>([])

function onKeydown(event: KeyboardEvent, index: number) {
  const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
  if (!step) return
  event.preventDefault()
  const count = props.breakdowns.length
  const next = (index + step + count) % count
  active.value = props.breakdowns[next].key
  tabs.value[next]?.focus()
}
</script>

<template>
  <section class="panel">
    <div class="panel-head head">
      <div class="head-left">
        <h2>{{ t('panel.breakdowns') }}</h2>
        <span class="badge num">{{ t('panel.rows', { n: exact(current.rows.length) }) }}</span>
      </div>
      <div class="tabs" role="tablist" :aria-label="t('panel.breakdowns')">
        <button
          v-for="(breakdown, index) in breakdowns"
          :key="breakdown.key"
          ref="tabs"
          type="button"
          role="tab"
          class="btn btn-sm tab"
          :class="{ 'btn-active': active === breakdown.key }"
          :aria-selected="active === breakdown.key"
          :tabindex="active === breakdown.key ? 0 : -1"
          @click="active = breakdown.key"
          @keydown="onKeydown($event, index)"
        >
          {{ t(breakdown.label) }}
        </button>
      </div>
    </div>

    <div role="tabpanel" :aria-label="t(current.label)">
      <AggregateTable :key="current.key" :dims="current.dims" :rows="current.rows" />
    </div>
  </section>
</template>

<style scoped>
.head-left {
  display: flex;
  align-items: center;
  gap: 10px;
}

.tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}
</style>
