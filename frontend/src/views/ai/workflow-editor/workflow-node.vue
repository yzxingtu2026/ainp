<script setup lang="ts">
import { Handle, Position } from '@xyflow/vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { nodeIcon } from './node-icons';
defineProps<{
  kind: string;
  title: string;
  summary: string;
  selected: boolean;
  status?: string;
  editable: boolean;
  wide?: boolean;
}>();
const emit = defineEmits<{ inspect: [] }>();
</script>

<template>
  <article
    class="workflow-node"
    :class="{ selected, wide, trigger: kind.startsWith('trigger.'), branch: kind === 'branch', end: kind === 'end' }"
  >
    <Handle
      v-if="!kind.startsWith('trigger.')"
      id="input"
      type="target"
      :position="Position.Left"
      :is-connectable="editable"
    />
    <slot>
      <header>
        <span class="node-chip">
          <Icon :icon="nodeIcon(kind)" />
        </span>
        <span class="node-title">{{ title }}</span>
      </header>
      <small v-if="summary">{{ summary }}</small>
    </slot>
    <slot name="fields" />
    <span v-if="status" class="status-badge" :class="status" :title="status" :aria-label="status">
      <i class="status-pulse" />
    </span>
    <button
      type="button"
      class="inspect nodrag"
      :title="$t('workflow.inspector')"
      :aria-label="$t('workflow.inspector')"
      @click.stop="emit('inspect')"
    >
      <Icon icon="mdi:magnify" />
    </button>
    <template v-if="kind === 'branch'">
      <span class="port yes">true</span>
      <Handle id="true" type="source" :position="Position.Right" :style="{ top: '32%' }" :is-connectable="editable" />
      <span class="port no">false</span>
      <Handle id="false" type="source" :position="Position.Right" :style="{ top: '72%' }" :is-connectable="editable" />
    </template>
    <Handle
      v-else-if="kind !== 'end'"
      id="default"
      type="source"
      :position="Position.Right"
      :is-connectable="editable"
    />
  </article>
</template>

<style scoped>
.workflow-node {
  --node-accent: var(--wf-cat-action, #477cbd);

  position: relative;
  min-width: 160px;
  max-width: 240px;
  padding: 12px 18px 26px;
  border-radius: var(--wf-radius, 12px);
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  background: var(--xy-node-background-color, white);
  color: var(--xy-node-color, #253449);
  box-shadow: var(--wf-shadow, 0 4px 16px rgba(15, 23, 42, 0.08), 0 1px 4px rgba(15, 23, 42, 0.06));
  transition:
    box-shadow var(--wf-duration, 0.18s) ease,
    transform var(--wf-duration, 0.18s) ease,
    border-color var(--wf-duration, 0.18s) ease;
}
.workflow-node:hover {
  transform: translateY(-1px);
  box-shadow: var(--wf-shadow-lift, 0 8px 24px rgba(15, 23, 42, 0.14), 0 2px 6px rgba(15, 23, 42, 0.08));
}
.inspect {
  position: absolute;
  left: 6px;
  bottom: 4px;
  display: flex;
  align-items: center;
  padding: 2px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
  opacity: 0.65;
}
.inspect:hover {
  background-color: rgba(137, 147, 165, 0.16);
  opacity: 1;
}
.wide {
  min-width: 220px;
  max-width: 320px;
}
header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
}
.node-chip {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 7px;
  background: color-mix(in srgb, var(--node-accent) 14%, transparent);
  color: var(--node-accent);
  font-size: 14px;
}
.node-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.trigger {
  --node-accent: var(--wf-cat-trigger, #248866);
}
.end {
  --node-accent: var(--wf-cat-end, #248866);
}
.branch {
  --node-accent: var(--wf-cat-control, #bd791c);

  padding-right: 40px;
}
.selected {
  border-color: rgb(var(--primary-color, 64 128 255) / 65%);
  box-shadow:
    0 0 0 2px rgb(var(--primary-color, 64 128 255) / 35%),
    var(--wf-shadow, 0 4px 16px rgba(15, 23, 42, 0.08));
}
.status-badge {
  position: absolute;
  top: 8px;
  right: 8px;
  display: flex;
  width: 8px;
  height: 8px;
}
.status-pulse {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: rgba(137, 147, 165, 0.7);
}
.status-badge.running .status-pulse,
.status-badge.queued .status-pulse {
  background: rgb(var(--info-color, 32 128 240));
  animation: wf-status-breathe 1.6s ease-in-out infinite;
}
.status-badge.succeeded .status-pulse {
  background: rgb(var(--success-color, 24 160 88));
}
.status-badge.failed .status-pulse {
  background: rgb(var(--error-color, 208 48 80));
}
@keyframes wf-status-breathe {
  0%,
  100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.45;
    transform: scale(0.8);
  }
}
.port {
  position: absolute;
  right: 6px;
  font-size: 9px;
}
.yes {
  top: 15%;
}
.no {
  top: 55%;
}
</style>
