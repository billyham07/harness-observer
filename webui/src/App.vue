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
          <ControlBar />
          <FilterBar />
          <FilterChips />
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

/* The chrome does not scroll, but the page under it does. Reserving the same
 * scrollbar gutter keeps their right edges on one line. */
.masthead {
  flex: none;
  overflow: hidden;
  scrollbar-gutter: stable;
  background: var(--surface);
  border-bottom: 1px solid var(--line);
}

.page {
  flex: 1;
  min-height: 0;
  overflow: auto;
  scrollbar-gutter: stable;
}

.page-fixed {
  overflow: hidden;
  scrollbar-gutter: auto;
  display: flex;
  flex-direction: column;
}

.banner {
  margin: 12px var(--gutter) 0;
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
