<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import { isObject } from '@/utils/workflow/graph';
import type { Values } from '@/utils/workflow/graph';
import type { PickerOption } from './labels';
import SourceSelect from './source-select.vue';

const props = defineProps<{
  value: Values;
  sources: PickerOption[];
  label?: string;
  invalidFields?: string[];
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const rows = computed(() => Object.entries(isObject(props.value.mapping) ? props.value.mapping : {}));

function update(rowsToSave: [string, unknown][]) {
  if (!props.disabled) emit('change', { mapping: Object.fromEntries(rowsToSave) });
}
function rename(index: number, name: string) {
  if (rows.value.some(([key], i) => i !== index && key === name)) {
    window.$message?.warning($t('workflow.eventKeyDuplicate'));
    return;
  }
  update(rows.value.map((entry, i) => (i === index ? [name, entry[1]] : entry)));
}
function add() {
  let i = rows.value.length + 1;
  while (rows.value.some(([name]) => name === 'field' + i)) i++;
  update([...rows.value, ['field' + i, '']]);
}
</script>

<template>
  <NFormItem data-field-key="mapping" :label="label ?? $t('workflow.endFields')">
    <div class="w-full space-y-2">
      <div v-for="([key, path], i) in rows" :key="i" class="space-y-1">
        <NInput
          :value="key"
          :placeholder="$t('workflow.endFieldName')"
          :aria-label="$t('workflow.endFieldName')"
          :disabled="disabled"
          @update:value="name => rename(i, name)"
        />
        <SourceSelect
          :value="typeof path === 'string' && path ? path : null"
          :options="sources"
          :disabled="disabled"
          :placeholder="$t('workflow.source')"
          @update:value="
            v =>
              update(v == null ? rows.filter((_, j) => i !== j) : rows.map((entry, j) => (i === j ? [key, v] : entry)))
          "
        />
        <small v-if="invalidFields?.includes(key)" role="alert">{{ $t('workflow.iterationOutputInvalid') }}</small>
        <NButton size="small" :disabled="disabled" @click="update(rows.filter((_, j) => i !== j))">
          {{ $t('common.delete') }}
        </NButton>
      </div>
      <NButton dashed size="small" :disabled="disabled" @click="add">{{ $t('workflow.addField') }}</NButton>
    </div>
  </NFormItem>
</template>
