<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, NodeRun, NodeRunLatest, Run } from '@/service/api/workflows';
import type { Graph } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { debugDuration } from '@/utils/workflow/node-debug';
import { motionDuration, runActive } from '@/utils/workflow/run-motion';
import { panelSource, panelState } from '@/utils/workflow/result-panel';
import { describe } from './catalog';
import NodeDebug from './node-debug.vue';
import NodeSnapshot from './node-snapshot.vue';
import CodeTag from '@/components/common/code-tag.vue';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';

const props = defineProps<{
  code: string;
  nodeId: string;
  graph: Graph;
  catalog: Catalog;
  debugDisabled: boolean;
  expanded: boolean;
  input: boolean;
  live?: NodeRun | null;
  activeRun?: Run | null;
  skipped?: boolean;
  hideError?: boolean;
  prepare: () => Promise<number | false>;
}>();
const emit = defineEmits<{
  toggle: [];
  autoExpand: [];
  inspect: [];
  started: [run: Run];
  finished: [record: NodeRun | null, status: string];
  copy: [path: string];
  preview: [source: string | AttachmentUrlSource];
}>();
const { hasAuth } = useAuth();
const latest = ref<NodeRunLatest | null>(null);
const loading = ref(false);
const debugRun = ref<Run | null>(null);
const debugRecord = ref<NodeRun | null>(null);
let generation = 0;
let pollGeneration = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let autoExpandEmitted = false;
const target = computed(() => props.graph.nodes.find(node => node.id === props.nodeId));
const info = computed(() => (target.value ? describe(target.value, props.catalog, props.graph) : undefined));
/** While inspecting a run, use records from that execution only. */
const record = computed(() => {
  const rows = [props.live, debugRecord.value, latest.value].filter((row): row is NodeRun => Boolean(row));
  if (props.activeRun) return rows.find(row => row.run_id === props.activeRun?.id) ?? null;
  if (!rows.length) return null;
  return rows.reduce((best, row) =>
    (Date.parse(row.started_at ?? '') || 0) > (Date.parse(best.started_at ?? '') || 0) ? row : best
  );
});
const state = computed(() =>
  panelState({
    record: record.value,
    skipped: props.skipped,
    expanded: props.expanded,
    input: props.input,
    pending: Boolean(debugRun.value)
  })
);
const tone = computed(() => record.value?.status ?? (props.skipped ? 'skipped' : (debugRun.value?.status ?? '')));
const statusKeys = {
  queued: 'workflow.statusQueued',
  running: 'workflow.statusRunning',
  succeeded: 'workflow.statusSucceeded',
  failed: 'workflow.statusFailed',
  skipped: 'workflow.statusSkipped',
  cancelled: 'workflow.statusCancelled'
} as const;
const statusLabel = computed(() => {
  const key = statusKeys[tone.value as keyof typeof statusKeys];
  return key ? $t(key) : '';
});
const sourceTag = computed(() => {
  const row = record.value;
  if (!row) return '';
  if (debugRecord.value && row.id === debugRecord.value.id) return 'debug';
  if (props.live && row.id === props.live.id) return panelSource(props.activeRun?.trigger_source);
  return panelSource(latest.value?.trigger_source);
});
const sourceKeys = {
  debug: 'workflow.resultPanel.sourceDebug',
  draft: 'workflow.resultPanel.sourceDraft',
  published: 'workflow.resultPanel.sourcePublished'
} as const;
const duration = computed(() => {
  const row = record.value;
  return row ? motionDuration(debugDuration(row.started_at, row.finished_at)) : '';
});
async function refresh() {
  const current = ++generation;
  if (!hasAuth('workflow.node_run_latest')) return;
  loading.value = true;
  try {
    const { data } = await workflows.nodeLatest(props.code, props.nodeId);
    if (current === generation) {
      latest.value = data ?? null;
      if (!autoExpandEmitted && !props.expanded && record.value?.status === 'failed') {
        autoExpandEmitted = true;
        emit('autoExpand');
      }
    }
  } finally {
    if (current === generation) loading.value = false;
  }
}
async function poll(id: string) {
  const current = pollGeneration;
  const status = await workflows.status(id);
  const nodes = await workflows.nodes(id);
  if (current !== pollGeneration || debugRun.value?.id !== id) return;
  if (status.data) debugRun.value = status.data;
  if (nodes.data) debugRecord.value = nodes.data.items.find(row => row.node_id === props.nodeId) ?? null;
  if (status.data && runActive(status.data)) timer = setTimeout(() => void poll(id), 1000);
  else emit('finished', debugRecord.value, debugRun.value?.status ?? 'failed');
}
function started(run: Run) {
  pollGeneration++;
  clearTimeout(timer);
  debugRun.value = run;
  debugRecord.value = null;
  emit('started', run);
  void poll(run.id);
}
watch(
  () => props.activeRun?.id,
  id => {
    if (id && debugRun.value && id !== debugRun.value.id) {
      pollGeneration++;
      clearTimeout(timer);
      debugRun.value = null;
      debugRecord.value = null;
    }
  }
);
watch(
  () => props.activeRun?.status,
  (status, previous) => {
    if (status && !runActive(props.activeRun) && status !== previous) void refresh();
  }
);
watch(
  () => props.live,
  (next, previous) => {
    if (!next && previous) void refresh();
  }
);
watch(
  [() => props.code, () => props.nodeId],
  () => {
    pollGeneration++;
    clearTimeout(timer);
    latest.value = null;
    debugRun.value = null;
    debugRecord.value = null;
    autoExpandEmitted = false;
    void refresh();
  },
  { immediate: true }
);
onScopeDispose(() => {
  generation++;
  pollGeneration++;
  clearTimeout(timer);
});
</script>

<template>
  <section
    v-if="state !== 'hidden'"
    class="wf-result"
    :class="[state, tone]"
    data-testid="node-result-panel"
    @wheel.stop
  >
    <button
      type="button"
      class="result-bar"
      data-testid="result-panel-bar"
      :aria-expanded="state === 'expanded'"
      :title="$t(state === 'expanded' ? 'workflow.resultPanel.collapse' : 'workflow.resultPanel.expand')"
      @click="emit('toggle')"
    >
      <span v-if="tone === 'running'" class="wf-spinner" />
      <i v-else class="result-dot" :class="tone" />
      <span v-if="input" class="result-title">{{ $t('workflow.resultPanel.debugTitle') }}</span>
      <span v-else-if="statusLabel" class="result-title">{{ statusLabel }}</span>
      <CodeTag v-if="record?.video" code-set="workflow.video_stage" :value="record.video.stage" />
      <StatusTag v-if="sourceTag" size="tiny" class="result-source" :kind="statusKindOf('runSource', sourceTag)" :label="$t(sourceKeys[sourceTag])" />
      <small v-if="duration" class="result-duration">{{ duration }}</small>
      <Icon icon="mdi:chevron-down" class="result-arrow" :class="{ open: state === 'expanded' }" />
    </button>
    <div v-if="state === 'expanded'" class="result-body" data-testid="result-panel-body">
      <NodeDebug
        v-if="input"
        :key="code + nodeId"
        :code="code"
        :node-id="nodeId"
        :graph="graph"
        :catalog="catalog"
        :disabled="debugDisabled"
        :prepare="prepare"
        @started="started"
      />
      <template v-else>
        <div v-if="loading && !record" class="result-skeleton" aria-hidden="true">
          <i />
          <i />
          <i />
        </div>
        <p v-else-if="!record && skipped" class="result-skipped">{{ $t('workflow.resultPanel.skipped') }}</p>
        <NodeSnapshot
          v-if="record"
          :record="record"
          :hide-error="hideError"
          :input="info?.input"
          :output="info?.output"
          :node-type="target?.type"
          :meta="false"
          @copy="emit('copy', $event)"
          @preview="emit('preview', $event)"
        />
        <NAlert v-if="debugRun?.error && !record?.error" type="error">{{ debugRun.error }}</NAlert>
        <NButton
          size="tiny"
          quaternary
          class="history-link"
          data-testid="result-panel-history"
          @click="emit('inspect')"
        >
          <template #icon><Icon icon="mdi:history" /></template>
          {{ $t('workflow.resultPanel.history') }}
        </NButton>
      </template>
    </div>
  </section>
</template>

<style scoped lang="scss">
.wf-result {
  --result-tone: var(--wf-run-muted, #8993a5);

  overflow: hidden;
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  border-top: 3px solid var(--result-tone);
  border-radius: var(--wf-radius, 12px);
  background: var(--wf-surface, rgb(var(--container-bg-color) / 88%));
  backdrop-filter: blur(var(--wf-blur, 10px));
  box-shadow: var(--wf-shadow-lift, 0 8px 24px rgba(15, 23, 42, 0.14));
  color: rgb(var(--base-text-color));
  font-size: 12px;
  text-align: left;

  &.succeeded {
    --result-tone: rgb(var(--success-color));
  }
  &.failed {
    --result-tone: rgb(var(--error-color));
  }
  &.running,
  &.queued {
    --result-tone: rgb(var(--primary-color));
  }
}
.result-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 6px 10px;
  border: none;
  background: transparent;
  color: inherit;
  font-size: 12px;
  cursor: pointer;
}
.result-dot {
  flex-shrink: 0;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--result-tone);
}
.result-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}
.result-source {
  flex-shrink: 0;
}
.result-duration {
  flex-shrink: 0;
  opacity: 0.65;
}
.result-arrow {
  flex-shrink: 0;
  margin-left: auto;
  font-size: 14px;
  transition: transform 0.15s ease;

  &.open {
    transform: rotate(180deg);
  }
}
.result-body {
  max-height: 320px;
  overflow-y: auto;
  padding: 8px 10px;
  border-top: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));

  @include scrollbar();
}
.result-skipped {
  margin: 4px 0;
  opacity: 0.7;
}
.history-link {
  margin-top: 6px;
}
.result-skeleton i {
  display: block;
  height: 10px;
  margin: 8px 0;
  border-radius: 4px;
  background: rgba(137, 147, 165, 0.2);
  animation: wf-skeleton 1.2s ease-in-out infinite;

  &:nth-child(2) {
    width: 75%;
  }
  &:nth-child(3) {
    width: 50%;
  }
}
@keyframes wf-skeleton {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}
@media (prefers-reduced-motion: reduce) {
  .result-arrow {
    transition: none;
  }
  .result-skeleton i {
    animation: none;
  }
}
</style>
