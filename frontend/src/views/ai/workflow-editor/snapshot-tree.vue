<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import type { Schema } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { mediaPreviewSource } from '@/utils/workflow/media';
import { $t } from '@/locales';
import { outputTypeIcon } from './card-fields';
import { snapshotRows } from './snapshot-tree';
import type { SnapshotRow } from './snapshot-tree';

const props = defineProps<{
  value: unknown;
  schema?: Schema | null;
  nodeType?: string;
  annotations?: Map<string, string>;
  placeholders?: Map<number, string>;
}>();
const emit = defineEmits<{ copy: [path: string]; preview: [source: AttachmentUrlSource] }>();
const expanded = ref(new Set<string>());
const failed = ref(new Set<string>());
const rows = computed(() => snapshotRows(props.value, props.schema, expanded.value, props.nodeType));
function toggle(path: string) {
  const next = new Set(expanded.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  expanded.value = next;
}
function markFailed(path: string) {
  failed.value = new Set(failed.value).add(path);
}
function openViewer(row: SnapshotRow) {
  if (row.media) emit('preview', mediaPreviewSource(row.media, row.label || row.path));
}
</script>

<template>
  <div class="snapshot-tree">
    <div v-for="row in rows" :key="row.path" class="tree-row" :style="{ paddingLeft: row.depth * 16 + 'px' }">
      <button
        v-if="row.expandable"
        type="button"
        class="tree-toggle"
        :aria-expanded="expanded.has(row.path)"
        @click="toggle(row.path)"
      >
        <Icon :icon="expanded.has(row.path) ? 'mdi:chevron-down' : 'mdi:chevron-right'" />
      </button>
      <span v-else class="tree-spacer" />
      <span class="tree-label" :title="row.help || row.path">
        <Icon :icon="outputTypeIcon(row.type)" class="tree-icon" />
        <span v-if="row.label" class="tree-name">{{ annotations?.get(row.path) ?? row.label }}</span>
        <small class="tree-type">{{ row.type }}</small>
        <span v-if="row.badge" class="tree-badge">{{ row.badge }}</span>
        <template v-else-if="row.media && !failed.has(row.path)">
          <button
            type="button"
            class="tree-thumb"
            :class="row.media.kind"
            :title="$t('workflow.resultPanel.openViewer')"
            :aria-label="$t('workflow.resultPanel.openViewer')"
            @click="openViewer(row)"
          >
            <img
              v-if="row.media.kind === 'image'"
              :src="row.media.url"
              :alt="row.label || row.path"
              loading="lazy"
              @error="markFailed(row.path)"
            />
            <template v-else>
              <Icon icon="mdi:film-open-play-outline" />
              <small>{{ $t('workflow.resultPanel.videoThumb') }}</small>
            </template>
          </button>
        </template>
        <a
          v-else-if="row.media"
          class="tree-value tree-media-link"
          :href="row.media.url"
          target="_blank"
          rel="noopener noreferrer"
          :title="$t('workflow.resultPanel.mediaFallback')"
        >
          {{ row.preview }}
        </a>
        <span v-else-if="row.preview !== undefined" class="tree-value">
          {{
            row.preview === 'null' && row.depth === 1 && /^\/[^/]+\/\d+$/.test(row.path)
              ? (placeholders?.get(Number(row.path.split('/')[2])) ?? row.preview)
              : row.preview
          }}
        </span>
        <button
          type="button"
          class="tree-copy"
          :title="$t('workflow.resultPanel.copyPath')"
          :aria-label="$t('workflow.resultPanel.copyPath')"
          @click="emit('copy', row.path)"
        >
          <Icon icon="mdi:content-copy" />
        </button>
      </span>
    </div>
  </div>
</template>

<style scoped>
.tree-row {
  display: flex;
  align-items: center;
  gap: 2px;
}
.tree-toggle {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  padding: 2px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font-size: 14px;
  line-height: 20px;
  cursor: pointer;
}
.tree-toggle:hover {
  background-color: rgba(137, 147, 165, 0.16);
}
.tree-spacer {
  flex-shrink: 0;
  width: 18px;
}
.tree-label {
  display: flex;
  min-width: 0;
  flex: 1;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  line-height: 20px;
}
.tree-icon {
  flex-shrink: 0;
  font-size: 13px;
  opacity: 0.8;
}
.tree-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tree-type {
  flex-shrink: 0;
  opacity: 0.55;
}
.tree-badge {
  flex-shrink: 0;
  opacity: 0.7;
}
.tree-value {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  overflow-wrap: anywhere;
}
.tree-copy {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  padding: 2px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font-size: 12px;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.15s ease;
}
.tree-row:hover .tree-copy,
.tree-copy:focus-visible {
  opacity: 0.7;
}
.tree-copy:hover {
  background-color: rgba(137, 147, 165, 0.16);
  opacity: 1;
}
.tree-thumb {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
  padding: 2px;
  border: 1px solid rgba(137, 147, 165, 0.24);
  border-radius: 6px;
  background: transparent;
  color: inherit;
  cursor: zoom-in;
}
.tree-thumb img {
  display: block;
  max-width: 72px;
  max-height: 40px;
  border-radius: 4px;
  object-fit: cover;
}
.tree-thumb.video {
  padding: 6px 8px;
  font-size: 16px;
  cursor: pointer;
}
.tree-thumb.video small {
  font-size: 11px;
  opacity: 0.7;
}
.tree-media-link {
  color: rgb(var(--primary-color));
  text-decoration: underline;
}
@media (prefers-reduced-motion: reduce) {
  .tree-copy {
    transition: none;
  }
}
</style>
