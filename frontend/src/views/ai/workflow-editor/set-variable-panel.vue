<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';
import type { Graph, Values } from '@/utils/workflow/graph';
import type { PickerOption } from './labels';
import SourceSelect from './source-select.vue';
import SchemaValue from './schema-value.vue';

const props = defineProps<{ graph: Graph; value: Values; sources: PickerOption[]; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: Values] }>();
const target = computed(() => String(props.value.target ?? ''));
const kind = computed(() => props.graph.variables?.[target.value]?.type ?? 'string');
type Operation = 'set' | 'concat' | 'add' | 'subtract' | 'merge' | 'append' | 'extend' | 'clear';
const operations: Record<string, Operation[]> = {
  string: ['set', 'concat'],
  number: ['set', 'add', 'subtract'],
  boolean: ['set'],
  object: ['set', 'merge'],
  array: ['set', 'append', 'extend', 'clear']
};
const operationOptions = computed(() =>
  (operations[kind.value] ?? ['set']).map(value => ({
    value,
    label: $t(`workflow.iterationOperation.${value}`)
  }))
);
const valueType = computed(() => {
  switch (props.value.operation) {
    case 'concat':
      return 'string';
    case 'add':
    case 'subtract':
      return 'number';
    case 'merge':
      return 'object';
    case 'extend':
      return 'array';
    case 'append':
      return undefined;
    default:
      return kind.value;
  }
});
function change(patch: Values) {
  if (!props.disabled) emit('change', { ...props.value, ...patch });
}
function chooseTarget(value: string | number | (string | number)[] | null) {
  const selected = String(value ?? '');
  const type = props.graph.variables?.[selected]?.type ?? 'string';
  change({ target: selected, operation: operations[type]?.[0] ?? 'set', value: undefined, source: '' });
}
</script>

<template>
  <NFormItem :label="$t('workflow.iterationTarget')">
    <AppSelect
      :value="target"
      :disabled="disabled"
      :options="Object.keys(graph.variables ?? {}).map(value => ({ label: value, value }))"
      @update:value="chooseTarget($event)"
    />
  </NFormItem>
  <NFormItem :label="$t('workflow.iterationOperationLabel')">
    <AppSelect
      :value="String(value.operation ?? 'set')"
      :disabled="disabled"
      :options="operationOptions"
      @update:value="change({ operation: $event, value: undefined, source: '' })"
    />
  </NFormItem>
  <template v-if="value.operation !== 'clear'">
    <NFormItem :label="$t('workflow.iterationValueSource')">
      <SourceSelect
        :value="typeof value.source === 'string' && value.source ? value.source : null"
        :options="sources"
        :disabled="disabled"
        @update:value="change({ source: $event ?? '', value: undefined })"
      />
    </NFormItem>
    <NFormItem :label="$t('workflow.iterationLiteralValue')">
      <SchemaValue
        :spec="valueType ? { type: valueType } : {}"
        :value="value.value"
        :disabled="disabled"
        @change="change({ value: $event, source: '' })"
      />
    </NFormItem>
  </template>
</template>
