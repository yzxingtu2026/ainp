<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import type { Schema } from '@/utils/workflow/graph';
import { encodeSegment, nodePath, outputTypeIcon, schemaType } from './card-fields';

interface TreeRow {
  path: string;
  label: string;
  type: string;
  depth: number;
  expandable: boolean;
  help?: string;
}

const props = defineProps<{ schema?: Schema | null; nodeId: string }>();
const emit = defineEmits<{ copy: [path: string] }>();
const expanded = ref(new Set<string>());
const rows = computed<TreeRow[]>(() => {
  const base = nodePath(props.nodeId);
  const result: TreeRow[] = [];
  const walk = (schema: Schema | null | undefined, parent: string, depth: number) => {
    const children = schema?.items
      ? {
          0: { ...schema.items, title: $t('workflow.arrayItem', { index: 1 }) }
        }
      : schema?.properties;
    for (const [key, spec] of Object.entries(children ?? {})) {
      const path = parent + '/' + encodeSegment(key);
      const expandable = Boolean(spec.items) || Object.keys(spec.properties ?? {}).length > 0;
      result.push({
        path,
        label: spec.title || key,
        type: schemaType(spec),
        depth,
        expandable,
        help: spec.description
      });
      if (expandable && expanded.value.has(path)) walk(spec, path, depth + 1);
    }
  };
  walk(props.schema, base, 0);
  if (!result.length) {
    result.push({
      path: base,
      label: $t('workflow.cardOutput'),
      type: 'any',
      depth: 0,
      expandable: false
    });
  }
  return result;
});
function toggle(path: string) {
  const next = new Set(expanded.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  expanded.value = next;
}
</script>

<template>
  <section class="output-tree">
    <h4>{{ $t('workflow.outputSchema') }}</h4>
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
      <button type="button" class="tree-label" :title="row.help || row.path" @click="emit('copy', row.path)">
        <Icon :icon="outputTypeIcon(row.type)" class="tree-icon" />
        <span class="tree-name">{{ row.label }}</span>
        <small class="tree-type">{{ row.type }}</small>
      </button>
      <slot name="action" :row="row" />
    </div>
  </section>
</template>

<style scoped>
.output-tree {
  margin-top: 12px;
}
h4 {
  margin: 0 0 4px;
  font-weight: 600;
}
.tree-row {
  display: flex;
  align-items: center;
  gap: 2px;
}
.tree-toggle,
.tree-label {
  display: flex;
  align-items: center;
  gap: 4px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font-size: 12px;
  line-height: 20px;
  cursor: pointer;
}
.tree-toggle {
  flex-shrink: 0;
  padding: 2px;
  font-size: 14px;
}
.tree-spacer {
  flex-shrink: 0;
  width: 18px;
}
.tree-label {
  min-width: 0;
  flex: 1;
  padding: 2px 4px;
  text-align: left;
}
.tree-toggle:hover,
.tree-label:hover {
  background-color: rgba(137, 147, 165, 0.16);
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
  margin-left: auto;
  opacity: 0.55;
}
</style>
