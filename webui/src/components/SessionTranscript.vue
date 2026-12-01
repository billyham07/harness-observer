<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { NInput } from 'naive-ui'
import { api, isAbort } from '@/api/client'
import type { SessionTranscript, TranscriptBlock, TranscriptImage, TranscriptMessage } from '@/api/types'
import { t } from '@/i18n'
import { exact, fmt, fmtTime } from '@/lib/format'
import { Latest } from '@/lib/latest'
import { renderMarkdown, type MarkdownMediaEntry } from '@/lib/markdown'
import Icon from './Icon.vue'

const props = defineProps<{
  harness: string
  sessionId: string
  sourceFile?: string
}>()

const transcript = ref<SessionTranscript | null>(null)
const loading = ref(false)
const error = ref('')
const latest = new Latest()

const search = ref('')
const textOnly = ref(false)
const expandThinking = ref(false)
const expandTools = ref(false)
const openBlocks = reactive<Record<string, boolean>>({})
const failedMedia = reactive<Record<string, boolean>>({})
const previewImage = ref<{ src: string; alt: string; mime?: string } | null>(null)
const copied = ref('')

async function load() {
  const { id, signal } = latest.begin()
  loading.value = true
  error.value = ''
  previewImage.value = null
  for (const k of Object.keys(openBlocks)) delete openBlocks[k]
  for (const k of Object.keys(failedMedia)) delete failedMedia[k]
  try {
    const res = await api.sessionTranscript(props.harness, props.sessionId, signal)
    if (!latest.isCurrent(id)) return
    transcript.value = res
  } catch (err) {
    if (isAbort(err) || !latest.isCurrent(id)) return
    transcript.value = null
    error.value = (err as Error).message
  } finally {
    if (latest.isCurrent(id)) loading.value = false
  }
}

watch(
  () => `${props.harness}\0${props.sessionId}`,
  () => void load(),
  { immediate: true },
)

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && previewImage.value) {
    previewImage.value = null
  }
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))

function mediaUrl(img: TranscriptImage): string {
  const h = transcript.value?.harness || props.harness
  const sid = transcript.value?.session_id || props.sessionId
  return api.sessionMediaUrl(h, sid, img.id)
}

function openPreview(img: TranscriptImage) {
  previewImage.value = {
    src: mediaUrl(img),
    alt: img.alt || '',
    mime: img.mime_type,
  }
}

function markdownMediaMap(blk: TranscriptBlock): Record<string, MarkdownMediaEntry> | undefined {
  const list = blk.inline_images
  if (!list?.length) return undefined
  const map: Record<string, MarkdownMediaEntry> = {}
  for (const img of list) {
    if (!img.href) continue
    map[img.href] = {
      src: mediaUrl(img),
      alt: img.alt,
      mime: img.mime_type,
    }
  }
  return Object.keys(map).length ? map : undefined
}

function onMarkdownClick(e: MouseEvent) {
  const target = e.target
  if (target instanceof HTMLImageElement && target.src) {
    previewImage.value = {
      src: target.src,
      alt: target.alt || '',
      mime: target.dataset.mediaMime || undefined,
    }
    return
  }
  const anchor = target instanceof Element ? target.closest<HTMLAnchorElement>('a.md-media-link') : null
  if (anchor?.dataset.mediaSrc) {
    e.preventDefault()
    previewImage.value = {
      src: anchor.dataset.mediaSrc,
      alt: anchor.dataset.mediaAlt || anchor.textContent?.trim() || '',
      mime: anchor.dataset.mediaMime || undefined,
    }
  }
}

async function copy(val: string) {
  try {
    await navigator.clipboard.writeText(val)
    copied.value = val
    setTimeout(() => {
      if (copied.value === val) copied.value = ''
    }, 1200)
  } catch {
    /* Clipboard unavailable */
  }
}

function blockKey(msgId: string, idx: number): string {
  return `${msgId}:${idx}`
}

function isBlockOpen(msgId: string, idx: number, type: TranscriptBlock['type']): boolean {
  const key = blockKey(msgId, idx)
  if (key in openBlocks) return openBlocks[key]
  return type === 'thinking' ? expandThinking.value : expandTools.value
}

function toggleBlock(msgId: string, idx: number, type: TranscriptBlock['type']) {
  const key = blockKey(msgId, idx)
  openBlocks[key] = !isBlockOpen(msgId, idx, type)
}

function toggleAllThinking() {
  expandThinking.value = !expandThinking.value
  for (const k of Object.keys(openBlocks)) delete openBlocks[k]
}

function toggleAllTools() {
  expandTools.value = !expandTools.value
  for (const k of Object.keys(openBlocks)) delete openBlocks[k]
}

function previewInput(raw?: string): string {
  if (!raw) return ''
  const oneLine = raw.replace(/\s+/g, ' ').trim()
  return oneLine.length > 90 ? oneLine.slice(0, 90) + '…' : oneLine
}

const hasThinking = computed(() =>
  (transcript.value?.messages ?? []).some((m) => m.blocks.some((b) => b.type === 'thinking')),
)
const hasTools = computed(() =>
  (transcript.value?.messages ?? []).some((m) => m.blocks.some((b) => b.type === 'tool_call')),
)

const filteredMessages = computed<TranscriptMessage[]>(() => {
  const list = transcript.value?.messages ?? []
  const q = search.value.trim().toLowerCase()
  const out: TranscriptMessage[] = []
  for (const msg of list) {
    const blocks = textOnly.value
      ? msg.blocks.filter((b) => b.type === 'text' || b.type === 'image')
      : msg.blocks
    if (!blocks.length) continue
    if (q) {
      const hit = blocks.some(
        (b) =>
          (b.text && b.text.toLowerCase().includes(q)) ||
          (b.tool_name && b.tool_name.toLowerCase().includes(q)) ||
          (b.tool_input && b.tool_input.toLowerCase().includes(q)) ||
          (b.tool_output && b.tool_output.toLowerCase().includes(q)) ||
          (b.image?.alt && b.image.alt.toLowerCase().includes(q)) ||
          (b.tool_images?.some((img) => img.alt && img.alt.toLowerCase().includes(q)) ?? false),
      )
      if (!hit) continue
    }
    out.push({ ...msg, blocks })
  }
  return out
})

function msgTokens(msg: TranscriptMessage): string {
  const u = msg.usage
  if (!u) return ''
  const total = u.input_tokens + u.cache_read_tokens + u.cache_write_tokens + u.output_tokens
  if (total <= 0) return ''
  return `${fmt(total)} tok (in ${fmt(u.input_tokens)} · cache ${fmt(u.cache_read_tokens)} · out ${fmt(u.output_tokens)})`
}
</script>

<template>
  <div class="transcript-root">
    <div v-if="loading" class="empty">{{ t('sessions.transcript.loading') }}</div>
    <div v-else-if="error" class="empty warn">{{ error }}</div>

    <div v-else-if="transcript && !transcript.available" class="unavail-card">
      <h3>{{ t('sessions.transcript.unavailable') }}</h3>
      <p>{{ transcript.notice }}</p>
      <div v-if="transcript.source_file || sourceFile" class="source-box">
        <span class="eyebrow">{{ t('logs.sourceFile') }}</span>
        <code class="code">{{ transcript.source_file || sourceFile }}</code>
        <button
          type="button"
          class="btn btn-sm"
          @click="copy(transcript.source_file || sourceFile || '')"
        >
          {{ copied === (transcript.source_file || sourceFile) ? t('logs.copied') : t('logs.copy') }}
        </button>
      </div>
    </div>

    <div v-else-if="!transcript?.messages?.length" class="empty">
      {{ transcript?.notice || t('sessions.transcript.empty') }}
    </div>

    <template v-else>
      <div class="tr-toolbar">
        <div class="tr-search">
          <NInput
            :value="search"
            size="small"
            clearable
            :placeholder="t('sessions.transcript.searchPh')"
            @update:value="search = $event"
          >
            <template #prefix>
              <Icon name="search" class="search-ico" />
            </template>
          </NInput>
        </div>

        <div class="tr-actions">
          <button
            type="button"
            class="btn btn-sm"
            :class="{ 'btn-active': textOnly }"
            @click="textOnly = !textOnly"
          >
            {{ t('sessions.transcript.textOnly') }}
          </button>
          <button
            v-if="hasThinking && !textOnly"
            type="button"
            class="btn btn-sm"
            :class="{ 'btn-active': expandThinking }"
            @click="toggleAllThinking"
          >
            {{ expandThinking ? t('sessions.transcript.hideThinking') : t('sessions.transcript.showThinking') }}
          </button>
          <button
            v-if="hasTools && !textOnly"
            type="button"
            class="btn btn-sm"
            :class="{ 'btn-active': expandTools }"
            @click="toggleAllTools"
          >
            {{ expandTools ? t('sessions.transcript.hideTools') : t('sessions.transcript.showTools') }}
          </button>
        </div>

        <div class="tr-meta">
          <span class="badge code">{{ transcript.format }}</span>
          <span class="muted num">
            {{
              transcript.truncated
                ? t('sessions.transcript.truncated', {
                    shown: exact(transcript.messages.length),
                    total: exact(transcript.total_messages),
                  })
                : t('sessions.transcript.messages', { n: exact(transcript.total_messages) })
            }}
          </span>
        </div>
      </div>

      <p v-if="transcript.notice" class="tr-notice">{{ transcript.notice }}</p>

      <div v-if="!filteredMessages.length" class="empty">{{ t('sessions.transcript.noMatch') }}</div>

      <div v-else class="msg-list">
        <article
          v-for="msg in filteredMessages"
          :key="msg.id"
          class="msg-card"
          :class="`role-${msg.role}`"
        >
          <header class="msg-head">
            <span class="role-pill" :class="`pill-${msg.role}`">
              {{ msg.role === 'user' ? t('sessions.transcript.roleUser') : t('sessions.transcript.roleAssistant') }}
            </span>
            <span v-if="msg.model" class="badge">{{ msg.model }}</span>
            <span v-if="msg.timestamp" class="msg-time num" :title="msg.timestamp">{{ fmtTime(msg.timestamp) }}</span>
            <span v-if="msgTokens(msg)" class="msg-usage num">{{ msgTokens(msg) }}</span>
          </header>

          <div class="msg-blocks">
            <template v-for="(blk, idx) in msg.blocks" :key="blockKey(msg.id, idx)">
              <!-- Thinking collapsible -->
              <div v-if="blk.type === 'thinking'" class="think-box">
                <button
                  type="button"
                  class="fold-head"
                  :aria-expanded="isBlockOpen(msg.id, idx, 'thinking')"
                  @click="toggleBlock(msg.id, idx, 'thinking')"
                >
                  <Icon
                    :name="isBlockOpen(msg.id, idx, 'thinking') ? 'chevron-down' : 'chevron-right'"
                    class="fold-ico"
                  />
                  <span class="think-label">{{ t('sessions.transcript.thinking') }}</span>
                  <span class="fold-meta num">{{ t('sessions.transcript.chars', { n: exact((blk.text || '').length) }) }}</span>
                </button>
                <div v-if="isBlockOpen(msg.id, idx, 'thinking')" class="think-body">
                  {{ blk.text }}
                </div>
              </div>

              <!-- Tool call + paired output -->
              <div v-else-if="blk.type === 'tool_call'" class="tool-box" :class="{ errored: blk.is_error }">
                <button
                  type="button"
                  class="fold-head"
                  :aria-expanded="isBlockOpen(msg.id, idx, 'tool_call')"
                  @click="toggleBlock(msg.id, idx, 'tool_call')"
                >
                  <Icon
                    :name="isBlockOpen(msg.id, idx, 'tool_call') ? 'chevron-down' : 'chevron-right'"
                    class="fold-ico"
                  />
                  <Icon name="terminal" class="tool-ico" />
                  <span class="tool-name code">{{ blk.tool_name || 'tool' }}</span>
                  <span class="badge" :class="blk.is_error ? 'badge-error' : 'badge-ok'">
                    {{ blk.is_error ? t('sessions.transcript.toolError') : t('sessions.transcript.toolOk') }}
                  </span>
                  <span v-if="blk.tool_images?.length" class="badge badge-media">
                    {{ t('sessions.transcript.images', { n: exact(blk.tool_images.length) }) }}
                  </span>
                  <span v-if="!isBlockOpen(msg.id, idx, 'tool_call') && blk.tool_input" class="tool-preview code">
                    {{ previewInput(blk.tool_input) }}
                  </span>
                </button>

                <div v-if="isBlockOpen(msg.id, idx, 'tool_call')" class="tool-body">
                  <div v-if="blk.tool_input" class="io-sec">
                    <div class="io-head">
                      <span class="eyebrow">{{ t('sessions.transcript.toolInput') }}</span>
                      <button type="button" class="btn btn-sm btn-ghost io-copy" @click="copy(blk.tool_input)">
                        {{ copied === blk.tool_input ? t('logs.copied') : t('logs.copy') }}
                      </button>
                    </div>
                    <pre class="io-pre code">{{ blk.tool_input }}</pre>
                  </div>
                  <div v-if="blk.tool_output" class="io-sec">
                    <div class="io-head">
                      <span class="eyebrow">{{ t('sessions.transcript.toolOutput') }}</span>
                      <button type="button" class="btn btn-sm btn-ghost io-copy" @click="copy(blk.tool_output)">
                        {{ copied === blk.tool_output ? t('logs.copied') : t('logs.copy') }}
                      </button>
                    </div>
                    <pre class="io-pre code" :class="{ 'io-err': blk.is_error }">{{ blk.tool_output }}</pre>
                  </div>
                  <div v-if="blk.tool_images?.length" class="io-sec">
                    <div class="io-head">
                      <span class="eyebrow">{{ t('sessions.transcript.toolImages') }}</span>
                    </div>
                    <div class="media-grid">
                      <figure v-for="img in blk.tool_images" :key="img.id" class="img-card">
                        <div v-if="failedMedia[img.id]" class="img-fallback">
                          <span>{{ t('sessions.transcript.imageLoadError') }}</span>
                          <span v-if="img.alt" class="img-caption">{{ img.alt }}</span>
                        </div>
                        <button
                          v-else
                          type="button"
                          class="img-thumb-btn"
                          :title="t('sessions.transcript.imageZoom')"
                          @click="openPreview(img)"
                        >
                          <img
                            class="img-thumb"
                            :src="mediaUrl(img)"
                            :alt="img.alt || t('sessions.transcript.imageZoom')"
                            loading="lazy"
                            @error="failedMedia[img.id] = true"
                          />
                        </button>
                        <figcaption v-if="img.alt || img.mime_type" class="img-meta">
                          <span v-if="img.alt" class="img-caption">{{ img.alt }}</span>
                          <span v-if="img.mime_type" class="img-mime code">{{ img.mime_type }}</span>
                        </figcaption>
                      </figure>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Image attachment -->
              <figure v-else-if="blk.type === 'image' && blk.image" class="img-card img-standalone">
                <div v-if="failedMedia[blk.image.id]" class="img-fallback">
                  <span>{{ t('sessions.transcript.imageLoadError') }}</span>
                  <span v-if="blk.image.alt" class="img-caption">{{ blk.image.alt }}</span>
                </div>
                <button
                  v-else
                  type="button"
                  class="img-thumb-btn"
                  :title="t('sessions.transcript.imageZoom')"
                  @click="openPreview(blk.image)"
                >
                  <img
                    class="img-thumb"
                    :src="mediaUrl(blk.image)"
                    :alt="blk.image.alt || t('sessions.transcript.imageZoom')"
                    loading="lazy"
                    @error="failedMedia[blk.image.id] = true"
                  />
                </button>
                <figcaption v-if="blk.image.alt || blk.image.mime_type" class="img-meta">
                  <span v-if="blk.image.alt" class="img-caption">{{ blk.image.alt }}</span>
                  <span v-if="blk.image.mime_type" class="img-mime code">{{ blk.image.mime_type }}</span>
                </figcaption>
              </figure>

              <!-- Markdown text -->
              <div
                v-else-if="blk.type === 'text' && blk.text"
                class="md-body"
                @click="onMarkdownClick"
                v-html="renderMarkdown(blk.text, markdownMediaMap(blk))"
              />
            </template>
          </div>
        </article>
      </div>
    </template>

    <Teleport to="body">
      <div
        v-if="previewImage"
        class="lightbox-backdrop"
        role="dialog"
        aria-modal="true"
        @click.self="previewImage = null"
      >
        <div class="lightbox-frame">
          <div class="lightbox-bar">
            <span v-if="previewImage.alt" class="lightbox-title">{{ previewImage.alt }}</span>
            <span v-if="previewImage.mime" class="badge code">{{ previewImage.mime }}</span>
            <div class="lightbox-actions">
              <a
                class="btn btn-sm"
                :href="previewImage.src"
                target="_blank"
                rel="noopener noreferrer"
              >
                {{ t('sessions.transcript.imageOpen') }}
              </a>
              <button type="button" class="btn btn-sm" @click="previewImage = null">
                {{ t('logs.close') }}
              </button>
            </div>
          </div>
          <div class="lightbox-stage" @click.self="previewImage = null">
            <img class="lightbox-img" :src="previewImage.src" :alt="previewImage.alt" />
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.transcript-root {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.warn {
  color: var(--warn);
}

.unavail-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-width: 72ch;
}

.unavail-card h3 {
  font-size: 15px;
  color: var(--ink);
}

.unavail-card p {
  margin: 0;
  font-size: 13px;
  color: var(--muted);
}

.source-box {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-subtle);
}

.source-box code {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.tr-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--line);
}

.tr-search {
  width: 260px;
  max-width: 100%;
}

.search-ico {
  width: 14px;
  height: 14px;
  color: var(--muted);
}

.tr-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.tr-meta {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
}

.tr-notice {
  margin: 0;
  padding: 8px 12px;
  border-radius: var(--r-2);
  background: var(--warn-soft);
  color: var(--warn);
  font-size: 12.5px;
}

.msg-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.msg-card {
  border: 1px solid var(--line);
  border-radius: var(--r-3);
  padding: 14px 16px;
  background: var(--surface);
}

.msg-card.role-user {
  background: var(--accent-soft);
  border-color: var(--accent-border);
  border-left: 3px solid var(--accent);
}

.msg-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}

.role-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 700;
}

.pill-user {
  background: var(--accent);
  color: var(--on-accent);
}

.pill-assistant {
  background: var(--surface-2);
  color: var(--ink);
}

.msg-time {
  font-size: 11.5px;
  color: var(--muted);
}

.msg-usage {
  margin-left: auto;
  font-size: 11.5px;
  color: var(--muted);
}

.msg-blocks {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

/* Collapsible Thinking */
.think-box {
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-subtle);
  overflow: hidden;
}

.fold-head {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  padding: 7px 10px;
  border: 0;
  background: transparent;
  text-align: left;
  cursor: pointer;
  font-size: 12px;
  color: var(--ink-2);
}

.fold-head:hover {
  background: var(--surface-2);
}

.fold-ico,
.tool-ico {
  width: 13px;
  height: 13px;
  color: var(--muted);
  flex: none;
}

.think-label {
  font-weight: 600;
  font-style: italic;
  color: var(--muted);
}

.fold-meta {
  font-size: 11px;
  color: var(--faint);
}

.think-body {
  padding: 10px 12px;
  border-top: 1px solid var(--line);
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--muted);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 360px;
  overflow: auto;
}

/* Tool Call Card */
.tool-box {
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-subtle);
  overflow: hidden;
}

.tool-box.errored {
  border-color: var(--error);
}

.tool-name {
  font-weight: 700;
  color: var(--ink);
}

.tool-preview {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--muted);
  font-size: 11.5px;
}

.tool-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 10px 12px;
  border-top: 1px solid var(--line);
  background: var(--surface);
}

.io-sec {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.io-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.io-copy {
  height: 22px;
  padding: 0 6px;
  font-size: 11px;
}

.io-pre {
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: var(--r-1);
  background: var(--surface-2);
  color: var(--ink);
  font-size: 11.5px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 320px;
  overflow: auto;
}

.io-pre.io-err {
  background: var(--error-soft);
  border-color: var(--error);
  color: var(--error);
}

/* Rendered Markdown */
.md-body {
  font-size: 13.5px;
  line-height: 1.65;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.md-body :deep(p) {
  margin: 0 0 8px;
}

.md-body :deep(p:last-child) {
  margin-bottom: 0;
}

.md-body :deep(h1),
.md-body :deep(h2),
.md-body :deep(h3),
.md-body :deep(h4) {
  margin: 12px 0 6px;
  font-weight: 700;
  line-height: 1.35;
}

.md-body :deep(h1) {
  font-size: 17px;
}

.md-body :deep(h2) {
  font-size: 15.5px;
}

.md-body :deep(h3) {
  font-size: 14px;
}

.md-body :deep(ul),
.md-body :deep(ol) {
  margin: 4px 0 8px;
  padding-left: 20px;
}

.md-body :deep(li) {
  margin-bottom: 3px;
}

.md-body :deep(code) {
  font-family: var(--mono);
  font-size: 0.88em;
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--surface-2);
  color: var(--ink);
}

.md-body :deep(pre) {
  margin: 8px 0;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-2);
  overflow-x: auto;
}

.md-body :deep(pre code) {
  padding: 0;
  background: transparent;
  font-size: 12px;
  line-height: 1.5;
}

.md-body :deep(blockquote) {
  margin: 8px 0;
  padding: 4px 12px;
  border-left: 3px solid var(--line-strong);
  color: var(--muted);
}

.md-body :deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 8px 0;
  font-size: 12.5px;
}

.md-body :deep(th),
.md-body :deep(td) {
  padding: 6px 10px;
  border: 1px solid var(--line);
  text-align: left;
}

.md-body :deep(th) {
  background: var(--surface-2);
  font-weight: 600;
}

.md-body :deep(a) {
  color: var(--accent);
}

.md-body :deep(.md-inline-img) {
  display: block;
  max-width: min(100%, 520px);
  max-height: 360px;
  margin: 8px 0;
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  cursor: zoom-in;
  object-fit: contain;
  background: var(--surface-2);
}

/* Image attachments & tool result gallery */
.badge-media {
  background: var(--accent-soft);
  color: var(--accent);
  border-color: var(--accent-border);
}

.media-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.img-card {
  margin: 0;
  display: inline-flex;
  flex-direction: column;
  max-width: min(100%, 480px);
  border: 1px solid var(--line);
  border-radius: var(--r-2);
  background: var(--surface-subtle);
  overflow: hidden;
}

.img-standalone {
  align-self: flex-start;
}

.img-thumb-btn {
  display: block;
  padding: 0;
  border: 0;
  background: var(--surface-2);
  cursor: zoom-in;
  line-height: 0;
}

.img-thumb {
  display: block;
  max-width: 100%;
  max-height: 320px;
  width: auto;
  height: auto;
  object-fit: contain;
}

.img-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 9px;
  border-top: 1px solid var(--line);
  font-size: 11px;
  color: var(--muted);
}

.img-caption {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.img-mime {
  margin-left: auto;
  flex: none;
  color: var(--faint);
}

.img-fallback {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px 14px;
  font-size: 12px;
  color: var(--muted);
}

/* Lightbox modal */
.lightbox-backdrop {
  position: fixed;
  inset: 0;
  z-index: 2000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(10, 14, 22, 0.84);
}

.lightbox-frame {
  display: flex;
  flex-direction: column;
  max-width: 94vw;
  max-height: 92vh;
  border: 1px solid var(--line-strong);
  border-radius: var(--r-3);
  background: var(--surface);
  overflow: hidden;
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.45);
}

.lightbox-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--line);
  background: var(--surface-subtle);
}

.lightbox-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lightbox-actions {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 8px;
}

.lightbox-stage {
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 16px;
  overflow: auto;
  background: var(--surface-2);
}

.lightbox-img {
  display: block;
  max-width: 88vw;
  max-height: 78vh;
  width: auto;
  height: auto;
  object-fit: contain;
}
</style>
