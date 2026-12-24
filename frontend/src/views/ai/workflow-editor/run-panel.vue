<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Detail, NodeRun, Run, Version } from '@/service/api/workflows';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { formatDateTime, formatRelativeDayTime } from '@/utils/datetime';
import { byNode, isObject, writeJson } from '@/utils/workflow/graph';
import type { Graph, Values } from '@/utils/workflow/graph';
import { debugDuration } from '@/utils/workflow/node-debug';
import { motionDuration } from '@/utils/workflow/run-motion';
import { runTimeline } from '@/utils/workflow/run-timeline';
import { copyPlainText } from '@/components/ai/clipboard';
import { describe, endOutputSchema } from './catalog';
import { nodeIcon } from './node-icons';
import MediaFailure from './media-failure.vue';
import { mediaFailures } from './media-failure';
import { nodeTitle } from './node-title';
import IterationTimeline from './iteration-timeline.vue';
import RunInput from './run-input.vue';
import NodeSnapshot from './node-snapshot.vue';
import CodeTag from '@/components/common/code-tag.vue';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import AppSelect from '@/components/common/app-select.vue';
import ButtonIcon from '@/components/custom/button-icon.vue';
const props = defineProps<{
  detail: Detail;
  catalog: Catalog;
  active: boolean;
  canvasIds?: string[];
  started?: Run | null;
}>();
const emit = defineEmits<{
  locate: [id: string];
  snapshot: [version: string, records: Record<string, NodeRun>, graph?: Graph, run?: Run, children?: NodeRun[]];
  copy: [path: string];
  preview: [source: string | AttachmentUrlSource];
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
const sourceKeys = {
  manual: 'workflow.source_manual',
  draft_debug: 'workflow.source_draft_debug',
  node_debug: 'workflow.source_node_debug',
  assistant: 'workflow.source_assistant',
  action_event: 'workflow.source_action_event',
  workflow: 'workflow.source_workflow'
} as const;
const sourceOptions = computed(() => Object.entries(sourceKeys).map(([value, key]) => ({ label: $t(key), value })));
function sourceLabel(value: string) {
  const key = sourceKeys[value as keyof typeof sourceKeys];
  return key ? $t(key) : value;
}
const statusKeys = {
  queued: 'workflow.statusQueued',
  running: 'workflow.statusRunning',
  succeeded: 'workflow.statusSucceeded',
  failed: 'workflow.statusFailed',
  cancelled: 'workflow.statusCancelled'
} as const;
function statusLabel(status: string) {
  const key = statusKeys[status as keyof typeof statusKeys];
  return key ? $t(key) : status;
}
const running = computed(() => selected.value && ['queued', 'running'].includes(selected.value.status));
const ordered = computed(() => runTimeline(records.value.filter(r => !r.parent_run_id)));
const mediaErrors = computed(() => mediaFailures(records.value, version.value?.graph_json, props.catalog));
const summarized = (row: NodeRun) =>
  mediaErrors.value.some(item => item.record.id === row.id || item.record.parent_run_id === row.id);
const failed = computed(() =>
  records.value.filter(record => !record.parent_run_id && record.status === 'failed' && !summarized(record))
);
const totalDuration = computed(() =>
  motionDuration(debugDuration(selected.value?.started_at, selected.value?.finished_at))
);
const runOutputSchema = computed(() =>
  version.value ? endOutputSchema(version.value.graph_json, props.catalog) : undefined
);
const versionBadge = computed(() => {
  if (!version.value) return $t('workflow.published');
  if (version.value.status === 'draft') return $t('workflow.draftRunBadge');
  return version.value.number > 0
    ? $t('workflow.publishedVersion', { number: version.value.number })
    : $t('workflow.published');
});
function relativeTime(value?: string) {
  return formatRelativeDayTime(value, { today: $t('workflow.today'), yesterday: $t('workflow.yesterday') });
}
function runDuration(run: Run) {
  return motionDuration(debugDuration(run.started_at, run.finished_at));
}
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
async function copyRunId() {
  if (!selected.value) return;
  if (await copyPlainText(selected.value.id)) window.$message?.success($t('workflow.runIdCopied'));
  else window.$message?.warning($t('workflow.copyFailed'));
}
function iterationNode(id: string) {
  return version.value?.graph_json.nodes.find(n => n.id === id && n.type === 'iteration');
}
function nodeTypeOf(id: string) {
  return version.value?.graph_json.nodes.find(n => n.id === id)?.type ?? '';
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
  return motionDuration(record.video?.elapsed_ms ?? debugDuration(record.started_at, record.finished_at));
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
    <section v-if="hasAuth('workflow.run')" class="wf-card manual-card">
      <header class="manual-head">
        <h3>{{ $t('workflow.run') }}</h3>
        <small>{{ $t('workflow.runSubtitle') }}</small>
      </header>
      <NAlert v-if="!detail.enabled || !detail.published_version_id" type="warning">
        {{ $t('workflow.runUnavailable') }}
      </NAlert>
      <RunInput
        :contract="detail.input_schema"
        :catalog="catalog"
        :value="form"
        @change="form = $event"
        @valid="validInput = $event"
      />
      <footer class="manual-foot">
        <NButton
          type="primary"
          :loading="busy"
          :disabled="!detail.enabled || !detail.published_version_id || !validInput"
          @click="start"
        >
          <template #icon><Icon icon="mdi:play" /></template>
          {{ $t('workflow.run') }}
        </NButton>
      </footer>
    </section>
    <div
      v-if="hasAuth('workflow.run_list') || selected"
      class="workbench"
      :class="{ single: !hasAuth('workflow.run_list') }"
    >
      <section v-if="hasAuth('workflow.run_list')" class="wf-card run-list">
        <div class="list-toolbar">
          <h3>{{ $t('workflow.runs') }}</h3>
          <AppSelect
            v-model:value="source"
            size="small"
            clearable
            class="source-filter"
            :options="sourceOptions"
            :placeholder="$t('workflow.sourceFilter')"
          />
          <ButtonIcon
            icon="mdi:refresh"
            class="list-refresh h-28px w-28px p-0"
            :tooltip-content="$t('workflow.refresh')"
            @click="loadList"
          />
        </div>
        <div class="list-scroll">
          <NEmpty v-if="!list.length" class="list-empty" :description="$t('workflow.noRun')">
            <template #extra>
              <small>{{ $t('workflow.noRunHint') }}</small>
            </template>
          </NEmpty>
          <div
            v-for="item in list"
            :key="item.id"
            role="button"
            tabindex="0"
            class="run-row"
            :class="{ active: selected?.id === item.id }"
            :aria-pressed="selected?.id === item.id"
            @click="select(item)"
            @keydown.enter.prevent="select(item)"
            @keydown.space.prevent="select(item)"
          >
            <span class="row-status" :class="item.status">
              <span v-if="item.status === 'running'" class="wf-spinner" />
              <Icon v-else-if="item.status === 'succeeded'" icon="mdi:check-circle" />
              <Icon v-else-if="item.status === 'failed'" icon="mdi:close-circle" />
              <Icon v-else-if="item.status === 'cancelled'" icon="mdi:minus-circle-outline" />
              <i v-else class="queued-dot" />
            </span>
            <span class="row-main">
              <span class="row-time">{{ relativeTime(item.started_at) }}</span>
              <span class="row-sub">
                <span class="source-pill">{{ sourceLabel(item.trigger_source) }}</span>
                <small v-if="runDuration(item)" class="row-duration">{{ runDuration(item) }}</small>
              </span>
            </span>
          </div>
        </div>
        <NPagination
          v-if="total > 20"
          v-model:page="page"
          simple
          size="small"
          class="list-pager"
          :page-size="20"
          :item-count="total"
        />
      </section>
      <section class="wf-card run-detail">
        <NEmpty v-if="!selected" class="detail-empty" :description="$t('workflow.selectRunHint')" />
        <template v-else>
          <header class="detail-head">
            <h3>{{ $t('workflow.runDetail') }}</h3>
            <div class="detail-meta">
              <span class="status-pill" :class="selected.status">
                <i class="status-dot" />
                {{ statusLabel(selected.status) }}
              </span>
              <StatusTag :kind="statusKindOf('runSource', selected.trigger_source)" :label="sourceLabel(selected.trigger_source)" />
              <StatusTag :kind="statusKindOf('versionStatus', version?.status === 'draft' ? 'draft' : 'published')" :label="versionBadge" />
              <small>{{ formatDateTime(selected.started_at) }}</small>
              <small v-if="totalDuration">{{ $t('workflow.nodeDebugDuration') }}: {{ totalDuration }}</small>
              <ButtonIcon
                icon="mdi:content-copy"
                class="copy-run-id h-24px w-24px p-0"
                :tooltip-content="$t('workflow.copyRunId')"
                @click="copyRunId"
              />
              <NButton v-if="running && hasAuth('workflow.run_cancel')" size="small" :loading="busy" @click="cancel">
                {{ $t('workflow.cancel') }}
              </NButton>
            </div>
          </header>
          <div class="detail-scroll">
            <NodeSnapshot
              :record="selected"
              level="run"
              :hide-error="mediaErrors.length > 0"
              :meta="false"
              :output="runOutputSchema"
              @copy="emit('copy', $event)"
              @preview="emit('preview', $event)"
            />
            <MediaFailure
              v-for="item in mediaErrors"
              :key="item.record.id"
              :record="item.record"
              :title="item.title"
              :target="item.target && canvasIds?.includes(item.target) ? item.target : undefined"
              @locate="emit('locate', $event)"
            />
            <h4>{{ $t('workflow.nodes') }}</h4>
            <NAlert v-if="failed.length" type="error" :title="$t('workflow.timelineFailed')" class="failed-alert">
              <p v-for="record in failed" :key="record.id" class="failed-summary">
                {{ titleOf(record.node_id) }} · {{ record.error || record.node_id }}
              </p>
            </NAlert>
            <NEmpty v-if="!ordered.length" :description="$t('workflow.noNodes')" />
            <NTimeline v-else>
              <NTimelineItem v-for="record in ordered" :key="record.id" :type="timelineType(record.status)">
                <template #header>
                  <button
                    type="button"
                    class="node-row"
                    :aria-expanded="expandedNodes.has(record.id)"
                    :title="$t(expandedNodes.has(record.id) ? 'workflow.collapse' : 'workflow.expand')"
                    @click="toggleNode(record.id)"
                  >
                    <Icon :icon="nodeIcon(nodeTypeOf(record.node_id))" class="node-kind" />
                    <span class="timeline-title" :class="{ failed: record.status === 'failed' }">
                      {{ titleOf(record.node_id) }}
                    </span>
                    <CodeTag
                      v-if="record.video && !expandedNodes.has(record.id)"
                      code-set="workflow.video_stage"
                      :value="record.video.stage"
                    />
                    <i class="node-dot" :class="record.status" />
                    <small v-if="nodeDuration(record)" class="node-duration">{{ nodeDuration(record) }}</small>
                    <Icon
                      icon="mdi:chevron-down"
                      class="node-chevron"
                      :class="{ open: expandedNodes.has(record.id) }"
                    />
                  </button>
                </template>
                <template #default>
                  <p v-if="record.error && !summarized(record)" class="error-summary">{{ record.error }}</p>
                  <IterationTimeline
                    v-if="iterationNode(record.node_id)"
                    :parent="record"
                    :records="records"
                    :node="iterationNode(record.node_id)!"
                    :catalog="catalog"
                    @copy="emit('copy', $event)"
                    @preview="emit('preview', $event)"
                  />
                  <NodeSnapshot
                    v-if="expandedNodes.has(record.id)"
                    :record="record"
                    :hide-error="summarized(record)"
                    :iteration="iterationNode(record.node_id)"
                    :children="records"
                    :node-type="nodeTypeOf(record.node_id)"
                    :input="inputSchema(record.node_id)"
                    :output="outputSchema(record.node_id)"
                    @copy="emit('copy', $event)"
                    @preview="emit('preview', $event)"
                  />
                </template>
              </NTimelineItem>
            </NTimeline>
          </div>
        </template>
      </section>
    </div>
  </section>
</template>

<style scoped lang="scss">
@use './editor-tokens.scss' as tokens;

.run-panel {
  display: grid;
  gap: 16px;
  max-width: 1080px;
  margin: 0 auto;
  padding: 16px;
  container-type: inline-size;
}
.wf-card {
  color: rgb(var(--base-text-color));

  @include tokens.workflow-floating-card;
}
h3 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}
h4 {
  margin: 16px 0 8px;
  font-weight: 600;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.manual-card {
  display: grid;
  gap: 10px;
  padding: 14px 16px;
}
.manual-head {
  display: flex;
  align-items: baseline;
  gap: 10px;

  small {
    opacity: 0.65;
  }
}
.manual-foot {
  display: flex;
  justify-content: flex-end;
}
.workbench {
  display: grid;
  grid-template-columns: 340px minmax(0, 1fr);
  gap: 16px;
  align-items: start;

  &.single {
    grid-template-columns: minmax(0, 1fr);
  }
}
.run-list {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.list-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--wf-border);

  h3 {
    flex-shrink: 0;
  }

  .source-filter {
    min-width: 0;
    flex: 1;
  }

  .list-refresh {
    flex-shrink: 0;
  }
}
.list-scroll {
  max-height: 560px;
  overflow-y: auto;
  padding: 6px;

  @include scrollbar();
}
.list-empty {
  margin: 24px 0;

  small {
    opacity: 0.65;
  }
}
.run-row {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: var(--wf-radius-small);
  cursor: pointer;
  transition: background-color var(--wf-duration) ease;

  &::before {
    content: '';
    position: absolute;
    top: 8px;
    bottom: 8px;
    left: 0;
    width: 3px;
    border-radius: 2px;
    background: rgb(var(--primary-color));
    opacity: 0;
    transition: opacity var(--wf-duration) ease;
  }

  &:hover {
    background: rgba(137, 147, 165, 0.12);
  }

  &:focus-visible {
    outline: 2px solid rgb(var(--primary-color) / 60%);
    outline-offset: -2px;
  }

  &.active {
    background: rgb(var(--primary-color) / 10%);

    &::before {
      opacity: 1;
    }
  }
}
.row-status {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  font-size: 18px;

  &.succeeded {
    color: rgb(var(--success-color));
  }

  &.failed {
    color: rgb(var(--error-color));
  }

  &.cancelled {
    color: var(--wf-handle);
  }

  .wf-spinner {
    border-color: rgb(var(--primary-color) / 30%);
    border-top-color: rgb(var(--primary-color));
  }
}
.queued-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--wf-handle);
  opacity: 0.7;
}
.row-main {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.row-time {
  overflow: hidden;
  font-size: 13px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-sub {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.source-pill {
  flex-shrink: 0;
  padding: 0 8px;
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.14);
  font-size: 11px;
  line-height: 18px;
}
.row-duration {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  opacity: 0.65;
}
.list-pager {
  justify-content: center;
  padding: 8px;
  border-top: 1px solid var(--wf-border);
}
.run-detail {
  min-width: 0;
  padding: 14px 16px;
}
.detail-empty {
  margin: 40px 0;
}
.detail-head {
  display: grid;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--wf-border);
}
.detail-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;

  small {
    opacity: 0.65;
  }

  .copy-run-id {
    flex-shrink: 0;
  }
}
.status-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 10px;
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.14);
  font-size: 12px;
  line-height: 18px;

  .status-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: currentColor;
  }

  &.succeeded {
    color: rgb(var(--success-color));
    background: rgb(var(--success-color) / 12%);
  }

  &.failed {
    color: rgb(var(--error-color));
    background: rgb(var(--error-color) / 12%);
  }

  &.running,
  &.queued {
    color: rgb(var(--info-color));
    background: rgb(var(--info-color) / 12%);
  }
}
.detail-scroll {
  max-height: 640px;
  overflow-y: auto;
  padding-top: 4px;

  @include scrollbar();
}
.failed-alert {
  border-radius: var(--wf-radius-small);
}
.node-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 4px 6px;
  border: none;
  border-radius: var(--wf-radius-small);
  background: transparent;
  color: inherit;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--wf-duration) ease;

  &:hover {
    background: rgba(137, 147, 165, 0.12);
  }

  &:focus-visible {
    outline: 2px solid rgb(var(--primary-color) / 60%);
    outline-offset: -2px;
  }
}
.node-kind {
  flex-shrink: 0;
  font-size: 15px;
  opacity: 0.8;
}
.timeline-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;

  &.failed {
    color: rgb(var(--error-color));
  }
}
.node-dot {
  flex-shrink: 0;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--wf-handle);

  &.succeeded {
    background: rgb(var(--success-color));
  }

  &.failed {
    background: rgb(var(--error-color));
  }

  &.running,
  &.queued {
    background: rgb(var(--primary-color));
  }
}
.node-duration {
  flex-shrink: 0;
  opacity: 0.65;
}
.node-chevron {
  flex-shrink: 0;
  margin-left: auto;
  font-size: 15px;
  opacity: 0.7;
  transition: transform var(--wf-duration) ease;

  &.open {
    transform: rotate(180deg);
  }
}
.failed-summary,
.error-summary {
  margin: 4px 0;
  overflow-wrap: anywhere;
}
.error-summary {
  color: rgb(var(--error-color));
}
@container (max-width: 899px) {
  .workbench {
    grid-template-columns: minmax(0, 1fr);
  }
}
@media (prefers-reduced-motion: reduce) {
  .run-row,
  .run-row::before,
  .node-row,
  .node-chevron {
    transition: none;
  }
}
</style>
