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
import NodeSnapshot from './node-snapshot.vue';

const props = defineProps<{
  code: string;
  nodeId: string;
  graph: Graph;
  catalog: Catalog;
  live?: NodeRun | null;
  activeRun?: Run | null;
  debugDisabled: boolean;
}>();
const emit = defineEmits<{
  debug: [];
  copyId: [];
  copy: [path: string];
  preview: [source: AttachmentUrlSource];
}>();
const { hasAuth } = useAuth();
const latest = ref<NodeRunLatest | null>(null);
const snapshot = computed(() => latest.value ?? props.live);
const loading = ref(false);
let generation = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
const target = computed(() => props.graph.nodes.find(node => node.id === props.nodeId));
const info = computed(() => (target.value ? describe(target.value, props.catalog) : undefined));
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
    if (running(props.activeRun?.status)) timer = setTimeout(() => void refresh(), 1000);
  } finally {
    if (current === generation) loading.value = false;
  }
}
watch(
  () => props.nodeId,
  () => {
    latest.value = null;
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
      <NodeSnapshot
        :record="snapshot"
        :input="info?.input"
        :output="info?.output"
        :node-type="target?.type"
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
