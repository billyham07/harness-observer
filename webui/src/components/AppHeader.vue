<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { currentLang, t, toggleLang } from '@/i18n'
import { SERIES } from '@/lib/palette'
import { navigate, state } from '@/composables/useQueryState'
import { useRefresh } from '@/composables/useRefresh'
import { useTheme } from '@/composables/useTheme'
import { useUpdate } from '@/composables/useUpdate'
import Icon from './Icon.vue'
import UpdateModal from './UpdateModal.vue'

const { status, label, tone } = useRefresh()
const { choice, cycle } = useTheme()
const {
  status: updateStatus,
  hasUpdate,
  busy: updateBusy,
  init: initUpdate,
  stop: stopUpdate,
  openModal: openUpdateModal,
} = useUpdate()

onMounted(() => initUpdate())
onBeforeUnmount(() => stopUpdate())

const themeIcon = computed(() => (choice.value === 'light' ? 'sun' : choice.value === 'dark' ? 'moon' : 'auto'))
const themeLabel = computed(() => `${t('theme.title')}: ${t(`theme.${choice.value}` as 'theme.auto')}`)
const wide = computed(() => state.view === 'sessions')
const updateBtnTitle = computed(() =>
  t('update.btnTitle', { version: updateStatus.value?.current_version || status.value?.version || 'dev' }),
)

const statusTitle = computed(() => {
  const lines = [t('status.title')]
  if (status.value?.db) lines.push(`${t('status.db')}: ${status.value.db}`)
  const build: string[] = []
  if (status.value?.version) build.push(status.value.version)
  if (status.value?.schema_version) build.push(t('status.schema', { n: status.value.schema_version }))
  if (build.length) lines.push(build.join(' · '))
  return lines.join('\n')
})
</script>

<template>
  <header class="appbar">
    <div class="appbar-inner" :class="{ wide }">
      <div class="brand">
        <span class="mark" aria-hidden="true">
          <i v-for="s in SERIES" :key="s.bucket" :style="{ background: `var(${s.cssVar})` }" />
        </span>
        <span class="wordmark">harness-observer</span>
      </div>

      <nav class="nav" :aria-label="t('nav.aria')">
        <a href="/" :aria-current="state.view === 'overview' ? 'page' : undefined" @click.prevent="navigate('overview')">
          {{ t('nav.overview') }}
        </a>
        <a
          href="/sessions"
          :aria-current="state.view === 'sessions' ? 'page' : undefined"
          @click.prevent="navigate('sessions')"
        >
          {{ t('nav.sessions') }}
        </a>
        <a href="/logs" :aria-current="state.view === 'logs' ? 'page' : undefined" @click.prevent="navigate('logs')">
          {{ t('nav.logs') }}
        </a>
      </nav>

      <div class="spacer" />

      <div class="status" :class="tone" :title="statusTitle" role="status">
        <span class="dot" aria-hidden="true" />
        <span class="status-text">{{ label }}</span>
      </div>

      <div class="utils">
        <button
          type="button"
          class="util"
          :class="{ 'util-update-pill': hasUpdate || updateBusy }"
          :title="updateBtnTitle"
          :aria-label="updateBtnTitle"
          @click="openUpdateModal()"
        >
          <Icon name="download" />
          <span v-if="hasUpdate && updateStatus?.latest" class="update-pill-text">
            {{ t('update.availablePill', { version: updateStatus.latest.tag_name }) }}
          </span>
        </button>
        <button
          type="button"
          class="util lang"
          :title="t('lang.title')"
          :aria-label="t('lang.title')"
          @click="toggleLang()"
        >
          {{ currentLang === 'zh' ? '中' : 'EN' }}
        </button>
        <button type="button" class="util" :title="themeLabel" :aria-label="themeLabel" @click="cycle()">
          <Icon :name="themeIcon" />
        </button>
      </div>
    </div>
    <UpdateModal />
  </header>
</template>

<style scoped>
.appbar {
  flex: none;
  background: var(--topbar-bg);
  backdrop-filter: blur(10px);
  border-bottom: 1px solid var(--line);
  z-index: 40;
}

.appbar-inner {
  max-width: var(--container-max);
  margin: 0 auto;
  height: 54px;
  padding: 0 var(--gutter);
  display: flex;
  align-items: center;
  gap: 20px;
}

.appbar-inner.wide {
  max-width: none;
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: none;
}

.mark {
  display: flex;
  gap: 2px;
  width: 16px;
  height: 18px;
}

.mark i {
  flex: 1;
  border-radius: 2px;
}

.wordmark {
  font-size: 15px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ink);
}

.nav {
  display: flex;
  align-items: center;
  gap: 4px;
}

.nav a {
  display: inline-flex;
  align-items: center;
  height: 32px;
  padding: 0 12px;
  border-radius: var(--r-2);
  color: var(--ink-2);
  text-decoration: none;
  font-size: 13px;
  font-weight: 600;
  transition:
    background-color 0.14s ease,
    color 0.14s ease;
}

.nav a:hover {
  background: var(--surface-2);
  color: var(--accent);
}

.nav a[aria-current='page'] {
  background: var(--accent-soft);
  color: var(--accent);
}

.spacer {
  flex: 1;
}

.status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  height: 28px;
  padding: 0 10px;
  border-radius: 999px;
  background: var(--surface-2);
  font-size: 12px;
  color: var(--muted);
  cursor: default;
}

.status-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dot {
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--faint);
}

.status.ok .dot {
  background: var(--ok);
}

.status.failed {
  background: var(--error-soft);
  color: var(--error);
}

.status.failed .dot {
  background: var(--error);
}

.status.running {
  background: var(--accent-soft);
  color: var(--accent);
}

.status.running .dot {
  background: var(--accent);
  animation: pulse 1.4s ease-in-out infinite;
}

@keyframes pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.25;
  }
}

.utils {
  display: flex;
  gap: 4px;
  flex: none;
}

.util {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface);
  color: var(--ink-2);
  cursor: pointer;
  transition:
    background-color 0.14s ease,
    border-color 0.14s ease,
    color 0.14s ease;
}

.util:hover {
  background: var(--surface-2);
  border-color: var(--line-strong);
  color: var(--accent);
}

.lang {
  font-size: 12px;
  font-weight: 700;
}

.util-update-pill {
  width: auto;
  padding: 0 10px;
  gap: 5px;
  background: var(--accent-soft);
  border-color: var(--accent-border);
  color: var(--accent);
}

.util-update-pill:hover {
  background: var(--accent-soft);
  border-color: var(--accent);
  color: var(--accent);
}

.update-pill-text {
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}

@media (max-width: 820px) {
  .appbar-inner {
    gap: 12px;
  }
  .status-text {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
  .status {
    padding: 0 8px;
  }
}

@media (max-width: 480px) {
  .wordmark {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .status.running .dot {
    animation: none;
  }
  .nav a,
  .util {
    transition: none;
  }
}
</style>
