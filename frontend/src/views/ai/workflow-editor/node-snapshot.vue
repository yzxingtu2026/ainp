<script setup lang="ts">
import { computed, ref } from 'vue';
import type { NodeRun, Snapshot } from '@/service/api/workflows';
import type { Schema } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { isObject, writeJson } from '@/utils/workflow/graph';
import { debugDuration } from '@/utils/workflow/node-debug';
import { $t } from '@/locales';
import { bodyOf } from '@/utils/workflow/iteration';
import { iterationRounds, roundLabels } from '@/utils/workflow/iteration-runs';
import type { GraphNode } from '@/utils/workflow/graph';
import CodeTag from '@/components/common/code-tag.vue';
import SnapshotTree from './snapshot-tree.vue';

const props = withDefaults(
  defineProps<{
    record: Snapshot;
    input?: Schema | null;
    output?: Schema | null;
    level?: 'node' | 'run';
    meta?: boolean;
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
const emit = defineEmits<{ copy: [path: string]; preview: [source: AttachmentUrlSource] }>();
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
const json = ref(false);
const duration = computed(() => debugDuration(props.record.started_at, props.record.finished_at));
const source = computed(() => ('trigger_source' in props.record ? String(props.record.trigger_source) : ''));
function emptyOutput(value: unknown) {
  if (value === null || value === undefined) return true;
  if (Array.isArray(value)) return value.length === 0;
  return isObject(value) && Object.keys(value).length === 0;
}
const showOutput = computed(() => props.level === 'node' || !emptyOutput(props.record.output_json));
</script>

<template>
  <NAlert v-if="record.error" type="error" :title="$t('workflow.error')">{{ record.error }}</NAlert>
  <NSpace align="center" size="small" class="snapshot-meta">
    <template v-if="meta">
      <CodeTag v-if="record.status" code-set="workflow.run_status" :value="record.status" />
      <NTag v-if="source === 'node_debug'" size="small" type="info">{{ $t('workflow.nodeDebug') }}</NTag>
      <NTag v-else-if="source === 'draft_debug'" size="small" type="warning">{{ $t('workflow.draftRunBadge') }}</NTag>
      <NTag v-else-if="source" size="small">{{ $t('workflow.published') }}</NTag>
      <small v-if="duration !== null">{{ $t('workflow.nodeDebugDuration') }}: {{ duration }} ms</small>
    </template>
    <NButton size="tiny" quaternary class="mode-toggle" @click="json = !json">
      {{ $t(json ? 'workflow.structured' : 'workflow.jsonMode') }}
    </NButton>
  </NSpace>
  <h4>{{ $t(level === 'run' ? 'workflow.input' : 'workflow.nodeInput') }}</h4>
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
    <h4>{{ $t(level === 'run' ? 'workflow.runOutput' : 'workflow.output') }}</h4>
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
  margin-top: 8px;
}
.snapshot-meta {
  margin-top: 8px;
}
</style>
