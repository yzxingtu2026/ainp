<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import type { Schema } from '@/utils/workflow/graph';
import { outputTypeIcon } from './card-fields';
import { snapshotRows } from './snapshot-tree';

const props = defineProps<{ value: unknown; schema?: Schema | null }>();
const expanded = ref(new Set<string>());
const rows = computed(() => snapshotRows(props.value, props.schema, expanded.value));
function toggle(path: string) {
  const next = new Set(expanded.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  expanded.value = next;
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
        <span v-if="row.label" class="tree-name">{{ row.label }}</span>
        <small class="tree-type">{{ row.type }}</small>
        <span v-if="row.badge" class="tree-badge">{{ row.badge }}</span>
        <span v-else-if="row.preview !== undefined" class="tree-value">{{ row.preview }}</span>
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
</style>
