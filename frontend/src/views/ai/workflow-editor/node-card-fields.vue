<script setup lang="ts">
import { computed } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { cardFieldLimit, outputTypeIcon } from './card-fields';
import type { CardInputRow, CardOutputRow } from './card-fields';

const props = defineProps<{ inputs: CardInputRow[]; outputs: CardOutputRow[] }>();
const emit = defineEmits<{ locate: [key: string]; copy: [path: string] }>();
const visible = computed(() => props.inputs.slice(0, cardFieldLimit));
const hidden = computed(() => props.inputs.length - visible.value.length);
</script>

<template>
  <div v-if="inputs.length" class="card-inputs">
    <button
      v-for="row in visible"
      :key="row.key"
      type="button"
      class="field-row nodrag"
      :title="row.label"
      @click.stop="emit('locate', row.key)"
    >
      <span class="field-name" :class="{ required: row.required }">{{ row.label }}</span>
      <span v-if="row.binding" class="binding-chip" :title="row.binding.path">{{ row.binding.label }}</span>
      <span v-else-if="row.badge" class="type-badge">{{ row.badge }}</span>
      <span v-else-if="row.preview !== undefined" class="field-value">{{ row.preview }}</span>
      <span v-else class="field-unset">{{ $t('workflow.unset') }}</span>
    </button>
    <button
      v-if="hidden > 0"
      type="button"
      class="field-more nodrag"
      @click.stop="emit('locate', inputs[cardFieldLimit].key)"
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
          <span class="port-dot" />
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
.field-name {
  flex-shrink: 0;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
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
  padding: 0 6px;
  border-radius: 999px;
  background-color: rgba(71, 124, 189, 0.18);
  font-size: 10px;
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
</style>
