<script setup lang="ts">
import { Handle, Position } from '@xyflow/vue';
import { Icon } from '@iconify/vue';
import CodeTag from '@/components/common/code-tag.vue';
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
        <Icon :icon="nodeIcon(kind)" />
        {{ title }}
      </header>
      <small v-if="summary">{{ summary }}</small>
    </slot>
    <slot name="fields" />
    <CodeTag v-if="status" code-set="workflow.run_status" :value="status" />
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
  position: relative;
  min-width: 160px;
  max-width: 240px;
  padding: 12px 18px 26px;
  border-radius: 8px;
  border: 1px solid #8893a3;
  border-left: 4px solid #477cbd;
  background: var(--xy-node-background-color, white);
  color: var(--xy-node-color, #253449);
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
small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.trigger {
  border-left-color: #248866;
}
.end {
  border-left-width: 1px;
  border-right: 4px solid #248866;
}
.branch {
  border-left-color: #bd791c;
  padding-right: 40px;
}
.selected {
  outline: 2px solid #4785cf;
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
