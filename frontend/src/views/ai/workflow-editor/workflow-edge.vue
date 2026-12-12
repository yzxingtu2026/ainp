<script setup lang="ts">
import { computed } from 'vue';
import { BaseEdge, getBezierPath } from '@xyflow/vue';
import type { Position } from '@xyflow/vue';

const props = defineProps<{
  id: string;
  sourceX: number;
  sourceY: number;
  targetX: number;
  targetY: number;
  sourcePosition: Position;
  targetPosition: Position;
  markerEnd?: string;
  active?: boolean;
}>();
const path = computed(
  () =>
    getBezierPath({
      sourceX: props.sourceX,
      sourceY: props.sourceY,
      targetX: props.targetX,
      targetY: props.targetY,
      sourcePosition: props.sourcePosition,
      targetPosition: props.targetPosition
    })[0]
);
const gradientId = computed(() => 'wf-edge-grad-' + props.id);
</script>

<template>
  <BaseEdge :id="id" :path="path" :marker-end="markerEnd" />
  <template v-if="active">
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
    <path class="wf-edge-flow" :d="path" :stroke="`url(#${gradientId})`" />
  </template>
</template>
