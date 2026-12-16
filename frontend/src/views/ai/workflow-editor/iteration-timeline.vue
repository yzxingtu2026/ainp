<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Catalog, NodeRun } from '@/service/api/workflows';
import type { GraphNode } from '@/utils/workflow/graph';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { bodyOf } from '@/utils/workflow/iteration';
import { iterationRounds, roundLabels } from '@/utils/workflow/iteration-runs';
import { $t } from '@/locales';
import { nodeTitle } from './node-title';
import NodeSnapshot from './node-snapshot.vue';

const props = defineProps<{ parent: NodeRun; records: NodeRun[]; node: GraphNode; catalog: Catalog }>();
const emit = defineEmits<{ copy: [path: string]; preview: [source: string | AttachmentUrlSource] }>();
const body = computed(() => bodyOf(props.node.config));
const rounds = computed(() => iterationRounds(props.parent, props.records, body.value));
const names = computed(() => new Map(body.value.nodes.map(n => [n.id, nodeTitle(n, props.catalog)])));
const expanded = ref(new Set<string>());
function toggle(key: string, event: Event) {
  if ((event.currentTarget as HTMLDetailsElement).open) expanded.value.add(key);
  else expanded.value.delete(key);
}
const tones = {
  skipped: 'warning',
  failed: 'error',
  continued: 'warning',
  broken: 'error',
  running: 'info',
  cancelled: 'default',
  pending: 'default',
  completed: 'success'
} as const;
</script>

<template>
  <details class="iteration-timeline" @toggle="toggle('timeline', $event)">
    <summary>{{ $t('workflow.iterationRounds') }} ({{ rounds.length }})</summary>
    <details
      v-for="round in expanded.has('timeline') ? rounds : []"
      :key="round.index"
      class="round"
      @toggle="toggle('item-' + round.index, $event)"
    >
      <summary>
        {{ $t('workflow.iterationRound', { index: round.index + 1 }) }}
        <NTag size="small" :type="tones[round.status]">{{ $t(roundLabels[round.status]) }}</NTag>
        <span v-if="round.placeholder">
          {{ $t('workflow.iterationPlaceholder', { reason: $t(roundLabels[round.status]) }) }}
        </span>
      </summary>
      <p v-if="round.reason && !round.rows.some(row => row.media_failure)">{{ round.reason }}</p>
      <details
        v-for="row in expanded.has('item-' + round.index) ? round.rows : []"
        :key="row.id"
        @toggle="toggle(row.id, $event)"
      >
        <summary>{{ names.get(row.node_id) ?? row.node_id }}</summary>
        <NodeSnapshot
          v-if="expanded.has(row.id)"
          :record="row"
          :hide-error="Boolean(row.media_failure)"
          :node-type="body.nodes.find(n => n.id === row.node_id)?.type"
          @copy="emit('copy', $event)"
          @preview="emit('preview', $event)"
        />
      </details>
    </details>
  </details>
</template>

<style scoped>
summary {
  cursor: pointer;
}
.round,
.round details {
  margin: 6px 0 6px 14px;
}
</style>
