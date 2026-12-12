<script setup lang="ts">
import { computed } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { cardFieldLimit, outputTypeIcon } from './card-fields';
import type { CardInputRow, CardOutputRow } from './card-fields';

const props = defineProps<{
  inputs: CardInputRow[];
  outputs: CardOutputRow[];
  nodeId?: string;
  editable?: boolean;
  branch?: boolean;
  aggregate?: boolean;
  dragActive?: boolean;
  dropTarget?: { key: string; valid: boolean } | null;
}>();
const emit = defineEmits<{
  locate: [key: string];
  copy: [path: string];
  bind: [key: string, event: MouseEvent];
  unbind: [key: string];
  bindStart: [path: string, event: PointerEvent];
}>();
const visible = computed(() => props.inputs.slice(0, props.branch || props.aggregate ? 1 : cardFieldLimit));
const hidden = computed(() => props.inputs.length - visible.value.length);
function dropClass(key: string) {
  if (!props.dragActive || props.dropTarget?.key !== key) return '';
  return props.dropTarget.valid ? 'drop-ok' : 'drop-bad';
}
</script>

<template>
  <div v-if="inputs.length" class="card-inputs">
    <div
      v-for="row in visible"
      :key="row.key"
      class="field-row nodrag"
      :class="dropClass(row.key)"
      role="button"
      tabindex="0"
      :title="row.label"
      :data-bind-node="row.bindable || branch ? nodeId : undefined"
      :data-bind-key="row.bindable || branch ? row.key : undefined"
      @click.stop="emit('locate', row.key)"
      @keydown.enter.stop="emit('locate', row.key)"
    >
      <span class="field-name" :class="{ required: row.required, summary: branch || aggregate }">{{ row.label }}</span>
      <span
        v-if="row.binding"
        class="binding-chip"
        :class="{ error: row.binding.issue }"
        :title="row.binding.issue ? $t(row.binding.issue) : row.binding.path"
      >
        <Icon v-if="row.binding.issue" icon="mdi:alert-circle-outline" class="chip-icon" />
        <Icon v-else :icon="outputTypeIcon(row.binding.type ?? 'any')" class="chip-icon" />
        <span class="chip-label">{{ row.binding.label }}</span>
      </span>
      <span v-else-if="row.badge" class="type-badge">{{ row.badge }}</span>
      <span v-else-if="row.preview !== undefined" class="field-value">{{ row.preview }}</span>
      <span v-else-if="!branch && !aggregate" class="field-unset">{{ $t('workflow.unset') }}</span>
      <button
        v-if="editable && row.binding?.issue"
        type="button"
        class="row-action"
        :title="$t('workflow.bindFix')"
        @click.stop="emit('bind', row.key, $event)"
      >
        <Icon icon="mdi:wrench-outline" />
      </button>
      <button
        v-if="editable && row.binding"
        type="button"
        class="row-action"
        :title="$t('workflow.unbind')"
        @click.stop="emit('unbind', row.key)"
      >
        <Icon icon="mdi:link-variant-off" />
      </button>
      <button
        v-if="editable && row.bindable && !row.binding"
        type="button"
        class="row-action"
        :title="$t('workflow.bind')"
        @click.stop="emit('bind', row.key, $event)"
      >
        <Icon icon="mdi:link-plus" />
      </button>
    </div>
    <button
      v-if="hidden > 0"
      type="button"
      class="field-more nodrag"
      @click.stop="emit('locate', inputs[visible.length].key)"
    >
      {{ $t('workflow.cardMore', { count: hidden }) }}
    </button>
  </div>
  <div v-if="outputs.length" class="card-outputs">
    <NTooltip v-for="row in outputs" :key="row.path" trigger="hover">
      <template #trigger>
        <button type="button" class="output-row nodrag" @click.stop="emit('copy', row.path)">
          <Icon :icon="outputTypeIcon(row.type)" class="output-icon" />
          <span class="output-name">{{ row.label || $t('workflow.cardOutput') }}</span>
          <span
            class="port-dot"
            :class="{ draggable: editable }"
            :title="editable ? $t('workflow.bindDragHint') : undefined"
            @pointerdown.stop.prevent="editable && emit('bindStart', row.path, $event)"
            @click.stop
          />
        </button>
      </template>
      {{ row.help || row.path }}
    </NTooltip>
  </div>
</template>

<style scoped>
.card-inputs {
  margin-top: 8px;
  border-top: 1px solid rgba(137, 147, 165, 0.3);
  padding-top: 6px;
}
.field-row,
.field-more,
.output-row {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 3px 4px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font-size: 11px;
  line-height: 16px;
  text-align: left;
  cursor: pointer;
}
.field-row:hover,
.field-more:hover,
.output-row:hover {
  background-color: rgba(137, 147, 165, 0.16);
}
.field-row.drop-ok {
  background-color: rgba(36, 136, 102, 0.22);
  outline: 1px solid #248866;
}
.field-row.drop-bad {
  background-color: rgba(208, 48, 80, 0.18);
  outline: 1px dashed #d03050;
  cursor: not-allowed;
}
.field-name {
  flex-shrink: 0;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}
.field-name.summary {
  max-width: 100%;
}
.field-name.required::after {
  content: ' *';
  color: #d03050;
}
.field-value,
.field-unset,
.binding-chip {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.field-value {
  margin-left: auto;
}
.field-unset {
  margin-left: auto;
  opacity: 0.55;
}
.binding-chip {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 3px;
  padding: 0 6px;
  border-radius: 999px;
  background-color: rgba(71, 124, 189, 0.18);
  font-size: 10px;
}
.binding-chip.error {
  background-color: rgba(208, 48, 80, 0.18);
  color: #d03050;
}
.chip-icon {
  flex-shrink: 0;
  font-size: 11px;
}
.chip-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-action {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  padding: 0 2px;
  border: none;
  background: transparent;
  color: inherit;
  font-size: 12px;
  cursor: pointer;
  opacity: 0.6;
}
.row-action:hover {
  opacity: 1;
}
.type-badge {
  margin-left: auto;
  font-family: monospace;
  opacity: 0.75;
}
.field-more {
  justify-content: center;
  opacity: 0.7;
}
.card-outputs {
  margin-top: 6px;
  border-top: 1px solid rgba(137, 147, 165, 0.3);
  padding-top: 4px;
}
.output-icon {
  flex-shrink: 0;
  font-size: 12px;
  opacity: 0.8;
}
.output-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.port-dot {
  flex-shrink: 0;
  margin-left: auto;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  border: 1px solid currentColor;
  opacity: 0.5;
}
.port-dot.draggable {
  width: 10px;
  height: 10px;
  cursor: grab;
  opacity: 0.85;
}
.port-dot.draggable:hover {
  background-color: currentColor;
}
</style>
