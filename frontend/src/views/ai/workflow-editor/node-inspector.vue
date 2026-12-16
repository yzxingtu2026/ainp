<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, NodeRun, NodeRunLatest, Run } from '@/service/api/workflows';
import type { Graph } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { formatDateTime } from '@/utils/datetime';
import { branchDraftIssue, describe } from './catalog';
import MediaFailure from './media-failure.vue';
import { mediaFailures } from './media-failure';
import IterationTimeline from './iteration-timeline.vue';
import NodeSnapshot from './node-snapshot.vue';

const props = defineProps<{
  code: string;
  nodeId: string;
  graph: Graph;
  catalog: Catalog;
  live?: NodeRun | null;
  children?: NodeRun[];
  activeRun?: Run | null;
  debugDisabled: boolean;
}>();
const emit = defineEmits<{
  locate: [id: string];
  debug: [];
  copyId: [];
  copy: [path: string];
  preview: [source: string | AttachmentUrlSource];
}>();
const { hasAuth } = useAuth();
const latest = ref<NodeRunLatest | null>(null);
const target = computed(() => props.graph.nodes.find(node => node.id === props.nodeId));
const snapshot = computed(() => {
  const run = props.activeRun;
  if (!run) return props.live ?? latest.value;
  return [props.live, latest.value].find(row => row?.run_id === run.id) ?? null;
});
const historicalChildren = ref<NodeRun[]>([]);
const failures = computed(() => {
  const root = snapshot.value;
  if (!root) return [];
  const children = (props.live ? (props.children ?? []) : historicalChildren.value).filter(
    row => row.parent_run_id === root.id
  );
  return mediaFailures([root, ...children], props.graph, props.catalog);
});
const loading = ref(false);
let generation = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
const info = computed(() => (target.value ? describe(target.value, props.catalog, props.graph) : undefined));
function running(status?: string) {
  return status === 'queued' || status === 'running';
}
async function refresh() {
  const current = ++generation;
  clearTimeout(timer);
  if (!hasAuth('workflow.node_run_latest')) return;
  loading.value = true;
  try {
    const { data } = await workflows.nodeLatest(props.code, props.nodeId);
    if (current !== generation) return;
    latest.value = data ?? null;
    if (target.value?.type === 'iteration' && data && !props.live && hasAuth('workflow.node_run_list')) {
      const rows: NodeRun[] = [];
      for (let page = 1; ; page++) {
        const result = await workflows.nodes(data.run_id, page);
        if (current !== generation) return;
        if (!result.data) break;
        rows.push(...result.data.items.filter(r => r.parent_run_id === data.id));
        if (!result.data.items.length || page * result.data.page_size >= result.data.total) break;
      }
      historicalChildren.value = rows;
    }
    if (running(props.activeRun?.status)) timer = setTimeout(() => void refresh(), 1000);
  } finally {
    if (current === generation) loading.value = false;
  }
}
watch(
  [() => props.code, () => props.nodeId],
  () => {
    latest.value = null;
    historicalChildren.value = [];
    void refresh();
  },
  { immediate: true }
);
watch(
  () => props.activeRun,
  () => void refresh()
);
watch(
  () => props.live,
  (next, previous) => {
    if (next && next !== previous) void refresh();
  }
);
onScopeDispose(() => {
  generation++;
  clearTimeout(timer);
});
</script>

<template>
  <div class="node-inspector">
    <NAlert v-if="target && branchDraftIssue(graph, target)" type="warning">{{ $t('workflow.branchInvalid') }}</NAlert>
    <details class="debug-info">
      <summary>{{ $t('workflow.debugInfo') }}</summary>
      <code>{{ nodeId }}</code>
      <NButton size="tiny" @click="emit('copyId')">{{ $t('workflow.copyNodeId') }}</NButton>
    </details>
    <NSpace align="center" size="small" class="inspector-actions">
      <NButton
        v-if="!debugDisabled"
        size="small"
        class="debug-entry"
        data-testid="inspector-debug"
        :disabled="debugDisabled"
        @click="emit('debug')"
      >
        {{ $t('workflow.nodeDebug') }}
      </NButton>
      <NButton size="small" :loading="loading" @click="refresh">{{ $t('workflow.refresh') }}</NButton>
    </NSpace>
    <NSpin v-if="loading && !snapshot" size="small" class="inspector-loading" />
    <NEmpty v-else-if="!snapshot" :description="$t('workflow.inspectorEmpty')" />
    <template v-else>
      <dl class="inspector-meta">
        <dt>{{ $t('workflow.startedAt') }}</dt>
        <dd>{{ formatDateTime(snapshot.started_at) }}</dd>
        <dt>{{ $t('workflow.finishedAt') }}</dt>
        <dd>{{ formatDateTime(snapshot.finished_at) }}</dd>
      </dl>
      <MediaFailure v-for="item in failures" :key="item.record.id" v-bind="item" @locate="emit('locate', $event)" />
      <IterationTimeline
        v-if="target?.type === 'iteration'"
        :parent="snapshot"
        :records="live ? (children ?? []) : historicalChildren"
        :node="target"
        :catalog="catalog"
        @copy="emit('copy', $event)"
        @preview="emit('preview', $event)"
      />
      <NodeSnapshot
        :record="snapshot"
        :hide-error="failures.length > 0"
        :input="info?.input"
        :output="info?.output"
        :node-type="target?.type"
        :iteration="target?.type === 'iteration' ? target : undefined"
        :children="live ? children : historicalChildren"
        @copy="emit('copy', $event)"
        @preview="emit('preview', $event)"
      />
    </template>
  </div>
</template>

<style scoped>
.node-inspector {
  display: grid;
  gap: 8px;
}
.inspector-actions {
  margin-top: 4px;
}
.inspector-loading {
  margin: 16px auto;
}
.inspector-meta {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 2px 12px;
  margin: 0;
  font-size: 12px;
}
.inspector-meta dt {
  font-weight: 600;
  opacity: 0.7;
}
.inspector-meta dd {
  margin: 0;
}
</style>
