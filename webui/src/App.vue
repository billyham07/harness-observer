<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { NConfigProvider } from 'naive-ui'
import { RouterView } from 'vue-router'
import AppHeader from '@/components/AppHeader.vue'
import ControlBar from '@/components/ControlBar.vue'
import FilterBar from '@/components/FilterBar.vue'
import FilterChips from '@/components/FilterChips.vue'
import { useBanner } from '@/composables/useBanner'
import { state } from '@/composables/useQueryState'
import { useRefresh } from '@/composables/useRefresh'
import { useNaiveTheme } from '@/lib/naiveTheme'

const { overrides, theme, locale, dateLocale } = useNaiveTheme()
const { message } = useBanner()
const { start, stop } = useRefresh()

const isSessionsView = computed(() => state.view === 'sessions')

watch(
  () => state.view,
  (view) =>
    (document.title =
      view === 'logs'
        ? 'harness-observer · Logs'
        : view === 'sessions'
          ? 'harness-observer · Sessions'
          : 'harness-observer'),
  { immediate: true },
)

onMounted(() => start())
onBeforeUnmount(() => stop())
</script>

<template>
  <NConfigProvider
    abstract
    :theme="theme"
    :theme-overrides="overrides"
    :locale="locale"
    :date-locale="dateLocale"
  >
    <div class="shell">
      <AppHeader />
      <div class="workspace">
        <div class="masthead">
          <div class="masthead-inner" :class="{ wide: isSessionsView }">
            <ControlBar />
            <FilterBar />
            <FilterChips />
          </div>
        </div>
        <div v-if="message" class="banner" role="alert">{{ message }}</div>
        <main class="page" :class="{ 'page-fixed': isSessionsView }">
          <RouterView />
        </main>
      </div>
    </div>
  </NConfigProvider>
</template>

<style scoped>
.shell {
  display: flex;
  flex-direction: column;
  height: 100%;
  overflow: hidden;
  background: var(--bg);
}

.workspace {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.masthead {
  flex: none;
  background: var(--surface);
  border-bottom: 1px solid var(--line);
}

.masthead-inner {
  max-width: var(--container-max);
  margin: 0 auto;
}

.masthead-inner.wide {
  max-width: none;
}

.page {
  flex: 1;
  min-height: 0;
  overflow: auto;
}

.page-fixed {
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.banner {
  max-width: var(--container-max);
  width: calc(100% - var(--gutter) * 2);
  margin: 12px auto 0;
  padding: 10px 14px;
  border: 1px solid var(--error);
  border-radius: var(--r-2);
  background: var(--error-soft);
  color: var(--error);
  font-size: 13px;
}

@media (max-width: 960px) {
  .page-fixed {
    overflow: auto;
  }
}
</style>
