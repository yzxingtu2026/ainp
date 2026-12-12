<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Detail, NodeRun, Run, Version } from '@/service/api/workflows';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { formatDateTime } from '@/utils/datetime';
import { byNode, isObject, writeJson } from '@/utils/workflow/graph';
import type { Graph, Values } from '@/utils/workflow/graph';
import { debugDuration } from '@/utils/workflow/node-debug';
import { runTimeline } from '@/utils/workflow/run-timeline';
import { describe } from './catalog';
import { nodeTitle } from './node-title';
import IterationTimeline from './iteration-timeline.vue';
import RunInput from './run-input.vue';
import NodeSnapshot from './node-snapshot.vue';
import AppSelect from '@/components/common/app-select.vue';
import CodeTag from '@/components/common/code-tag.vue';
const props = defineProps<{ detail: Detail; catalog: Catalog; active: boolean; started?: Run | null }>();
const emit = defineEmits<{
  snapshot: [version: string, records: Record<string, NodeRun>, graph?: Graph, run?: Run, children?: NodeRun[]];
}>();
const { hasAuth } = useAuth();
const list = ref<Run[]>([]),
  total = ref(0),
  page = ref(1);
const selected = ref<Run | null>(null),
  records = ref<NodeRun[]>([]),
  version = ref<Version | null>(null);
const expandedNodes = ref(new Set<string>());
const form = ref<Values>({ input: {} }),
  busy = ref(false);
const runInput = computed(() => form.value.input ?? {});
const validInput = ref(true);
const source = ref<string | null>(null);
const sourceOptions = computed(() => [
  { label: $t('workflow.nodeDebug'), value: 'node_debug' },
  { label: $t('workflow.draftRunBadge'), value: 'draft_debug' },
  { label: $t('workflow.source_manual'), value: 'manual' },
  { label: $t('workflow.source_workflow'), value: 'workflow' },
  { label: $t('workflow.source_assistant'), value: 'assistant' },
  { label: $t('workflow.source_action_event'), value: 'action_event' }
]);
const running = computed(() => selected.value && ['queued', 'running'].includes(selected.value.status));
const ordered = computed(() => runTimeline(records.value.filter(r => !r.parent_run_id)));
const failed = computed(() => records.value.filter(record => !record.parent_run_id && record.status === 'failed'));
const totalDuration = computed(() => debugDuration(selected.value?.started_at, selected.value?.finished_at));
let timer: ReturnType<typeof setTimeout> | undefined;
let generation = 0,
  listGeneration = 0,
  runKey = crypto.randomUUID(),
  disposed = false;
watch(
  () => writeJson(form.value),
  () => {
    runKey = crypto.randomUUID();
  }
);
async function loadList() {
  if (!hasAuth('workflow.run_list')) return;
  const current = ++listGeneration;
  const { data } = await workflows.runs(props.detail.code, page.value, 20, source.value ?? undefined);
  if (current === listGeneration && data) {
    list.value = data.items;
    total.value = data.total;
  }
}
async function resolveVersion(id: string, current: number) {
  if (id === props.detail.version.id) {
    version.value = props.detail.version;
    return;
  }
  if (!hasAuth('workflow.version_list')) return;
  for (let p = 1; ; p++) {
    const { data } = await workflows.versions(props.detail.code, p);
    if (!data || current !== generation) return;
    const found = data.items.find(v => v.id === id);
    if (found) {
      version.value = found;
      return;
    }
    if (p * data.page_size >= data.total || !data.items.length) return;
  }
}
async function refresh(id: string, current: number) {
  if (current !== generation || !selected.value) return;
  if (hasAuth('workflow.run_get')) {
    const { data } = await workflows.status(id);
    if (current !== generation) return;
    if (data) selected.value = data;
  }
  if (hasAuth('workflow.node_run_list')) {
    const next: NodeRun[] = [];
    for (let p = 1; ; p++) {
      const { data } = await workflows.nodes(id, p);
      if (current !== generation) return;
      if (!data) break;
      next.push(...data.items);
      if (next.length >= data.total || !data.items.length) {
        records.value = next;
        const roots = byNode(next.filter(r => !r.parent_run_id));
        const children = next.filter(r => r.parent_run_id);
        const extra: [NodeRun[]?] = children.length ? [children] : [];
        emit('snapshot', selected.value.version_id, roots, selected.value.graph_snapshot, selected.value, ...extra);
        break;
      }
    }
  }
  if (current !== generation) return;
  if (running.value && hasAuth('workflow.run_get')) timer = setTimeout(() => void refresh(id, current), 1000);
  else await loadList();
}
function select(run: Run) {
  clearTimeout(timer);
  selected.value = run;
  version.value = null;
  records.value = [];
  expandedNodes.value = new Set();
  emit('snapshot', run.version_id, {}, undefined, run);
  const current = ++generation;
  if (run.graph_snapshot)
    version.value = { id: run.version_id, number: 0, status: 'draft', graph_json: run.graph_snapshot };
  else void resolveVersion(run.version_id, current);
  void refresh(run.id, current);
}
async function start() {
  if (busy.value || !isObject(runInput.value) || !validInput.value) return;
  busy.value = true;
  try {
    const { data } = await workflows.run(props.detail.code, runInput.value, runKey);
    if (data && !disposed) {
      runKey = crypto.randomUUID();
      select(data);
      page.value = 1;
      await loadList();
    }
  } finally {
    busy.value = false;
  }
}
async function cancel() {
  if (busy.value || !selected.value) return;
  busy.value = true;
  const id = selected.value.id;
  try {
    const { data } = await workflows.cancel(id);
    if (data && !disposed && selected.value?.id === id) select(data);
  } finally {
    busy.value = false;
  }
}
function iterationNode(id: string) {
  return version.value?.graph_json.nodes.find(n => n.id === id && n.type === 'iteration');
}
function outputSchema(id: string) {
  const node = version.value?.graph_json.nodes.find(n => n.id === id);
  return node ? describe(node, props.catalog, version.value?.graph_json).output : undefined;
}
function inputSchema(id: string) {
  const node = version.value?.graph_json.nodes.find(n => n.id === id);
  return node ? describe(node, props.catalog).input : undefined;
}
function titleOf(id: string) {
  const node = version.value?.graph_json.nodes.find(n => n.id === id);
  return node ? nodeTitle(node, props.catalog) : id;
}
function nodeDuration(record: NodeRun) {
  return debugDuration(record.started_at, record.finished_at);
}
function timelineType(status: string) {
  if (status === 'failed') return 'error';
  if (status === 'succeeded') return 'success';
  if (status === 'running' || status === 'queued') return 'info';
  return 'default';
}
function toggleNode(id: string) {
  const next = new Set(expandedNodes.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expandedNodes.value = next;
}
watch(source, () => {
  page.value = 1;
  if (props.active) void loadList();
});
watch(
  () => props.started,
  run => {
    if (run) {
      select(run);
      page.value = 1;
      void loadList();
    }
  },
  { immediate: true }
);
watch(
  [() => props.active, page],
  () => {
    if (props.active) void loadList();
  },
  { immediate: true }
);
onScopeDispose(() => {
  disposed = true;
  generation++;
  listGeneration++;
  clearTimeout(timer);
});
</script>

<template>
  <section class="run-panel">
    <NCard v-if="hasAuth('workflow.run')" :title="$t('workflow.run')" size="small">
      <RunInput :catalog="catalog" :value="form" @change="form = $event" @valid="validInput = $event" />
      <NButton
        type="primary"
        :loading="busy"
        :disabled="!detail.enabled || !detail.published_version_id || !validInput"
        @click="start"
      >
        {{ $t('workflow.run') }}
      </NButton>
      <small v-if="!detail.enabled || !detail.published_version_id">{{ $t('workflow.runUnavailable') }}</small>
    </NCard>
    <NCard v-if="hasAuth('workflow.run_list')" :title="$t('workflow.runs')" size="small">
      <template #header-extra>
        <NButton size="small" @click="loadList">{{ $t('workflow.refresh') }}</NButton>
      </template>
      <AppSelect v-model:value="source" clearable :options="sourceOptions" :placeholder="$t('workflow.sourceFilter')" />
      <NEmpty v-if="!list.length" :description="$t('workflow.noRun')" />
      <NSpace v-for="item in list" :key="item.id" align="center">
        <NButton text @click="select(item)">{{ formatDateTime(item.started_at) }} · {{ item.id }}</NButton>
        <CodeTag code-set="workflow.run_status" :value="item.status" />
        <NTag v-if="item.trigger_source === 'node_debug'" size="small" type="info">{{ $t('workflow.nodeDebug') }}</NTag>
        <NTag v-if="item.trigger_source === 'draft_debug'" size="small" type="warning">
          {{ $t('workflow.draftRunBadge') }}
        </NTag>
      </NSpace>
      <NPagination v-if="total > 20" v-model:page="page" :page-size="20" :item-count="total" />
    </NCard>
    <NCard v-if="selected" :title="selected.id" size="small">
      <NSpace align="center">
        <CodeTag code-set="workflow.run_status" :value="selected.status" />
        <NTag v-if="selected.trigger_source === 'node_debug'" size="small" type="info">
          {{ $t('workflow.nodeDebug') }}
        </NTag>
        <NTag v-else-if="selected.trigger_source === 'draft_debug'" size="small" type="warning">
          {{ $t('workflow.draftRunBadge') }}
        </NTag>
        <NTag v-else size="small">{{ $t('workflow.published') }}</NTag>
        <small>{{ formatDateTime(selected.started_at) }}</small>
        <small v-if="totalDuration !== null">{{ $t('workflow.nodeDebugDuration') }}: {{ totalDuration }} ms</small>
        <NButton v-if="running && hasAuth('workflow.run_cancel')" :loading="busy" @click="cancel">
          {{ $t('workflow.cancel') }}
        </NButton>
      </NSpace>
      <NodeSnapshot :record="selected" level="run" :meta="false" />
      <h3>{{ $t('workflow.nodes') }}</h3>
      <NAlert v-if="failed.length" type="error" :title="$t('workflow.timelineFailed')">
        <p v-for="record in failed" :key="record.id" class="failed-summary">
          {{ titleOf(record.node_id) }} · {{ record.error || record.node_id }}
        </p>
      </NAlert>
      <NEmpty v-if="!ordered.length" :description="$t('workflow.noNodes')" />
      <NTimeline v-else>
        <NTimelineItem v-for="record in ordered" :key="record.id" :type="timelineType(record.status)">
          <template #header>
            <NSpace align="center" size="small">
              <span class="timeline-title" :class="{ failed: record.status === 'failed' }">
                {{ titleOf(record.node_id) }}
              </span>
              <CodeTag code-set="workflow.run_status" :value="record.status" />
              <small v-if="nodeDuration(record) !== null">{{ nodeDuration(record) }} ms</small>
            </NSpace>
          </template>
          <template #default>
            <p v-if="record.error" class="error-summary">{{ record.error }}</p>
            <NButton size="tiny" quaternary class="io-toggle" @click="toggleNode(record.id)">
              {{ $t(expandedNodes.has(record.id) ? 'workflow.collapse' : 'workflow.expand') }}
            </NButton>
            <IterationTimeline
              v-if="iterationNode(record.node_id)"
              :parent="record"
              :records="records"
              :node="iterationNode(record.node_id)!"
              :catalog="catalog"
            />
            <NodeSnapshot
              v-if="expandedNodes.has(record.id)"
              :record="record"
              :iteration="iterationNode(record.node_id)"
              :children="records"
              :node-type="version?.graph_json.nodes.find(n => n.id === record.node_id)?.type"
              :input="inputSchema(record.node_id)"
              :output="outputSchema(record.node_id)"
            />
          </template>
        </NTimelineItem>
      </NTimeline>
    </NCard>
  </section>
</template>

<style scoped>
.run-panel {
  display: grid;
  gap: 16px;
  max-width: 1080px;
  margin: 0 auto;
  padding: 16px;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
h3 {
  margin: 16px 0 8px;
  font-weight: 600;
}
.timeline-title.failed {
  color: #d03050;
  font-weight: 600;
}
.failed-summary,
.error-summary {
  margin: 4px 0;
  overflow-wrap: anywhere;
}
.error-summary {
  color: #d03050;
}
</style>
