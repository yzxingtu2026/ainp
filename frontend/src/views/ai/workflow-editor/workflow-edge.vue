<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue';
import { BaseEdge, EdgeLabelRenderer, getBezierPath } from '@xyflow/vue';
import type { Position } from '@xyflow/vue';
import { $t } from '@/locales';
import { arrowTarget } from '@/utils/workflow/edge-geometry';

defineOptions({ inheritAttrs: false });

const props = defineProps<{
  id: string;
  sourceX: number;
  sourceY: number;
  targetX: number;
  targetY: number;
  sourcePosition?: Position;
  targetPosition?: Position;
  selected?: boolean;
  editable?: boolean;
  connecting?: boolean;
  activeFlow?: boolean;
}>();
const emit = defineEmits<{ remove: [id: string] }>();

const hovered = ref(false);
let hideTimer: ReturnType<typeof setTimeout> | undefined;
function show() {
  clearTimeout(hideTimer);
  hovered.value = true;
}
function hide() {
  clearTimeout(hideTimer);
  hideTimer = setTimeout(() => {
    hovered.value = false;
  }, 150);
}
onScopeDispose(() => clearTimeout(hideTimer));

const geometry = computed(() => {
  const target = arrowTarget(props.targetX, props.targetY, props.targetPosition);
  return getBezierPath({
    sourceX: props.sourceX,
    sourceY: props.sourceY,
    targetX: target.x,
    targetY: target.y,
    sourcePosition: props.sourcePosition,
    targetPosition: props.targetPosition
  });
});
const label = computed(() =>
  getBezierPath({
    sourceX: props.sourceX,
    sourceY: props.sourceY,
    targetX: props.targetX,
    targetY: props.targetY,
    sourcePosition: props.sourcePosition,
    targetPosition: props.targetPosition
  })
);
const active = computed(() => hovered.value || Boolean(props.selected));
const removable = computed(() => Boolean(props.editable) && !props.connecting && active.value);
const gradientId = computed(() => 'wf-edge-grad-' + props.id);
const marker = computed(() => (active.value ? 'url(#wf-arrow-active)' : 'url(#wf-arrow)'));
</script>

<template>
  <g @pointerenter="show" @pointerleave="hide">
    <BaseEdge
      :id="id"
      :path="geometry[0]"
      class="workflow-edge"
      :class="{ active }"
      :marker-end="marker"
      :interaction-width="24"
    />
  </g>
  <template v-if="activeFlow">
    <defs>
      <linearGradient
        :id="gradientId"
        gradientUnits="userSpaceOnUse"
        :x1="sourceX"
        :y1="sourceY"
        :x2="targetX"
        :y2="targetY"
      >
        <stop offset="0%" :style="{ stopColor: 'rgb(var(--primary-color))', stopOpacity: 0.25 }" />
        <stop offset="100%" :style="{ stopColor: 'rgb(var(--primary-color))' }" />
      </linearGradient>
    </defs>
    <path class="wf-edge-flow" :d="geometry[0]" :stroke="`url(#${gradientId})`" marker-end="url(#wf-arrow-flow)" />
  </template>
  <EdgeLabelRenderer>
    <button
      v-if="removable"
      type="button"
      class="edge-remove nodrag nopan"
      :style="{ transform: `translate(-50%, -50%) translate(${label[1]}px, ${label[2]}px)` }"
      :title="$t('workflow.edgeRemove')"
      :aria-label="$t('workflow.edgeRemove')"
      @pointerenter="show"
      @pointerleave="hide"
      @pointerdown.stop
      @click.stop="emit('remove', id)"
    >
      ×
    </button>
  </EdgeLabelRenderer>
</template>

<style scoped>
:deep(path.workflow-edge.active) {
  stroke: var(--workflow-edge-active-color, #4785cf);
  stroke-width: 2.5;
}
.edge-remove {
  position: absolute;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 1px solid var(--workflow-edge-active-color, #4785cf);
  border-radius: 50%;
  background: var(--xy-node-background-color, #fff);
  color: var(--workflow-edge-active-color, #4785cf);
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
  pointer-events: all;
}
.edge-remove:hover {
  border-color: #d03050;
  background: #d03050;
  color: #fff;
}
</style>
