<script setup lang="ts">
import { computed, ref } from 'vue';
import type { NodeRun, Snapshot } from '@/service/api/workflows';
import type { Schema } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { isObject, writeJson } from '@/utils/workflow/graph';
import { debugDuration } from '@/utils/workflow/node-debug';
import { motionDuration } from '@/utils/workflow/run-motion';
import { videoErrorKey, videoStageHistory } from '@/utils/workflow/video-stage';
import { formatDateTime } from '@/utils/datetime';
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import { bodyOf } from '@/utils/workflow/iteration';
import { iterationRounds, roundLabels } from '@/utils/workflow/iteration-runs';
import type { GraphNode } from '@/utils/workflow/graph';
import CodeTag from '@/components/common/code-tag.vue';
import SnapshotTree from './snapshot-tree.vue';
import MediaFailure from './media-failure.vue';
import AgentHistory from './agent-history.vue';

const props = withDefaults(
  defineProps<{
    record: Snapshot;
    input?: Schema | null;
    output?: Schema | null;
    level?: 'node' | 'run';
    meta?: boolean;
    hideError?: boolean;
    nodeType?: string;
    iteration?: GraphNode;
    children?: NodeRun[];
  }>(),
  {
    input: null,
    output: null,
    level: 'node',
    meta: true,
    nodeType: undefined,
    iteration: undefined,
    children: undefined
  }
);
const emit = defineEmits<{ copy: [path: string]; preview: [source: string | AttachmentUrlSource] }>();
const inputSchema = computed(() =>
  props.nodeType === 'iteration'
    ? {
        type: 'object',
        properties: {
          input_length: { title: $t('workflow.iterationInputLength') },
          executed: { title: $t('workflow.iterationExecuted') },
          completed: { title: $t('workflow.iterationCompleted') },
          continued: { title: $t('workflow.iterationContinued') },
          broken: { title: $t('workflow.iterationBroken') },
          skip_errors: { title: $t('workflow.iterationSkipped') }
        }
      }
    : props.input
);
const placeholders = computed(() => {
  const labels = new Map<number, string>();
  if (props.iteration && 'node_id' in props.record) {
    for (const round of iterationRounds(props.record as NodeRun, props.children ?? [], bodyOf(props.iteration.config)))
      if (round.placeholder)
        labels.set(round.index, $t('workflow.iterationPlaceholder', { reason: $t(roundLabels[round.status]) }));
  }
  return labels;
});
const aggregateNotes = computed(() => {
  const notes = new Map<string, string>();
  if (props.nodeType === 'aggregate' && Array.isArray(props.record.input_json)) {
    props.record.input_json.forEach((group, index) => {
      if (!isObject(group) || typeof group.name !== 'string') return;
      const labels = [
        group.name,
        group.matched == null
          ? $t('workflow.aggregateAllNull')
          : $t('workflow.aggregateMatched', { index: group.matched })
      ];
      if (Array.isArray(group.skipped))
        for (const position of group.skipped) labels.push($t('workflow.aggregateSkipped', { index: position }));
      notes.set('/' + index, labels.join(' · '));
    });
  }
  return notes;
});
const knowledgeStatus = computed(() => {
  const output = props.record.output_json;
  if (props.nodeType !== 'agent' || !isObject(output) || !isObject(output.knowledge)) return null;
  switch (output.knowledge.status) {
    case 'not_searched':
      return 'workflow.agentKnowledgeUnused';
    case 'empty':
      return 'workflow.agentKnowledgeEmpty';
    case 'recalled':
      return 'workflow.agentKnowledgeHit';
    default:
      return null;
  }
});
const imageShortfall = computed(() => {
  const output = props.record.output_json;
  if (props.nodeType !== 'image.generate' || !isObject(output)) return null;
  const { requested_count: requested, returned_count: returned, count } = output;
  return typeof requested === 'number' && typeof returned === 'number' && returned < requested && returned === count
    ? { requested, returned }
    : null;
});
const json = ref(false);
const duration = computed(() => motionDuration(debugDuration(props.record.started_at, props.record.finished_at)));
const stageRows = computed(() => videoStageHistory(props.record.video));
const errorKey = computed(() => videoErrorKey(props.record.video?.error_category));
const source = computed(() => ('trigger_source' in props.record ? String(props.record.trigger_source) : ''));
function emptyOutput(value: unknown) {
  if (value === null || value === undefined) return true;
  if (Array.isArray(value)) return value.length === 0;
  return isObject(value) && Object.keys(value).length === 0;
}
const showOutput = computed(() => props.level === 'node' || !emptyOutput(props.record.output_json));
</script>

<template>
  <MediaFailure v-if="!hideError && record.media_failure" :record="record" />
  <NAlert v-else-if="!hideError && record.error" type="error" :title="$t('workflow.error')">{{ record.error }}</NAlert>
  <AgentHistory v-if="record.agent" :key="record.id" :agent="record.agent" />
  <NAlert v-if="knowledgeStatus" type="info">{{ $t(knowledgeStatus) }}</NAlert>
  <NAlert v-if="imageShortfall" type="warning">{{ $t('workflow.imageShortfall', imageShortfall) }}</NAlert>
  <NSpace v-if="record.video" align="center" size="small" class="video-stage">
    <CodeTag code-set="workflow.video_stage" :value="record.video.stage" />
    <small>{{ $t('workflow.videoElapsed') }} {{ motionDuration(record.video.elapsed_ms) }}</small>
    <small v-if="!record.video.finished_at">
      {{ $t('workflow.stageElapsed') }} {{ motionDuration(record.video.stage_elapsed_ms) }}
    </small>
    <StatusTag v-if="errorKey && !record.media_failure" kind="danger" :label="$t(errorKey)" />
  </NSpace>
  <NAlert v-if="record.video?.stage === 'unknown'" type="warning" class="video-unknown">
    {{ $t('workflow.videoUnknownHint') }}
  </NAlert>
  <details v-if="stageRows.length" class="stage-history">
    <summary>{{ $t('workflow.stageHistory') }} ({{ stageRows.length }})</summary>
    <ol>
      <li v-for="row in stageRows" :key="row.stage + row.startedAt">
        <CodeTag code-set="workflow.video_stage" :value="row.stage" />
        <small :title="$t('workflow.startedAt')">{{ formatDateTime(row.startedAt) }}</small>
        <small :title="$t('workflow.finishedAt')">
          {{ row.finishedAt ? formatDateTime(row.finishedAt) : $t('workflow.stageRunning') }}
        </small>
        <small v-if="row.durationMs !== null" class="stage-duration">{{ motionDuration(row.durationMs) }}</small>
      </li>
    </ol>
  </details>
  <NSpace v-if="meta" align="center" size="small" class="snapshot-meta">
    <CodeTag v-if="record.status" code-set="workflow.run_status" :value="record.status" />
    <StatusTag v-if="source === 'node_debug'" kind="info" :label="$t('workflow.nodeDebug')" />
    <StatusTag v-else-if="source === 'draft_debug'" kind="warning" :label="$t('workflow.draftRunBadge')" />
    <StatusTag v-else-if="source" kind="success" :label="$t('workflow.published')" />
    <small v-if="duration">{{ $t('workflow.nodeDebugDuration') }}: {{ duration }}</small>
  </NSpace>
  <div class="snapshot-head">
    <h4>{{ $t(level === 'run' ? 'workflow.input' : 'workflow.nodeInput') }}</h4>
    <div class="mode-switch" role="group" :aria-label="$t('workflow.structured')">
      <button
        type="button"
        class="mode-structured"
        :class="{ active: !json }"
        :aria-pressed="!json"
        @click="json = false"
      >
        {{ $t('workflow.structured') }}
      </button>
      <button type="button" class="mode-json" :class="{ active: json }" :aria-pressed="json" @click="json = true">
        {{ $t('workflow.jsonMode') }}
      </button>
    </div>
  </div>
  <p v-for="path in !json && aggregateNotes.size ? [] : record.skipped_sources" :key="path">
    {{ $t('workflow.sourceSkipped') }} ·
    <code>{{ path }}</code>
  </p>
  <pre v-if="json">{{ writeJson(record.input_json, true) }}</pre>
  <SnapshotTree
    v-else
    :value="record.input_json"
    :schema="inputSchema"
    :annotations="aggregateNotes"
    :node-type="nodeType"
    @copy="emit('copy', $event)"
    @preview="emit('preview', $event)"
  />
  <template v-if="showOutput">
    <div class="snapshot-head">
      <h4>{{ $t(level === 'run' ? 'workflow.runOutput' : 'workflow.output') }}</h4>
      <div class="mode-switch" role="group" :aria-label="$t('workflow.structured')">
        <button
          type="button"
          class="mode-structured"
          :class="{ active: !json }"
          :aria-pressed="!json"
          @click="json = false"
        >
          {{ $t('workflow.structured') }}
        </button>
        <button type="button" class="mode-json" :class="{ active: json }" :aria-pressed="json" @click="json = true">
          {{ $t('workflow.jsonMode') }}
        </button>
      </div>
    </div>
    <pre v-if="json">{{ writeJson(record.output_json, true) }}</pre>
    <SnapshotTree
      v-else
      :value="record.output_json"
      :schema="output"
      :placeholders="placeholders"
      :node-type="nodeType"
      @copy="emit('copy', $event)"
      @preview="emit('preview', $event)"
    />
  </template>
</template>

<style scoped>
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
h4 {
  font-weight: 600;
  margin: 0;
}
.snapshot-meta {
  margin-top: 8px;
}
.stage-history {
  margin-top: 6px;
}
.stage-history summary {
  cursor: pointer;
}
.stage-history ol {
  margin: 4px 0;
  padding-left: 18px;
}
.stage-history li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin: 4px 0;
}
.stage-duration {
  opacity: 0.65;
}
.snapshot-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-top: 8px;
}
.mode-switch {
  display: inline-flex;
  flex-shrink: 0;
  padding: 2px;
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.1);
}
.mode-switch button {
  padding: 1px 10px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: inherit;
  font-size: 11px;
  line-height: 18px;
  cursor: pointer;
  opacity: 0.7;
  transition:
    background-color var(--wf-duration, 0.18s) ease,
    opacity var(--wf-duration, 0.18s) ease;
}
.mode-switch button.active {
  background: rgb(var(--container-bg-color, 255 255 255));
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.12);
  font-weight: 600;
  opacity: 1;
}
@media (prefers-reduced-motion: reduce) {
  .mode-switch button {
    transition: none;
  }
}
</style>
