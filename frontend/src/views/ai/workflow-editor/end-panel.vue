<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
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
const duplicateRow = ref(-1);

function update(rowsToSave: [string, unknown][]) {
  if (props.disabled) return;
  duplicateRow.value = -1;
  emit('change', { mapping: Object.fromEntries(rowsToSave) });
}
function rename(index: number, name: string) {
  if (rows.value.some(([key], i) => i !== index && key === name)) {
    duplicateRow.value = index;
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
      <div
        v-for="([key, path], i) in rows"
        :key="i"
        class="field-card"
        :class="{ invalid: duplicateRow === i || invalidFields?.includes(key) }"
      >
        <div class="field-card-head">
          <NInput
            class="field-card-name"
            size="small"
            :value="key"
            :placeholder="$t('workflow.endFieldName')"
            :aria-label="$t('workflow.endFieldName')"
            :disabled="disabled"
            @update:value="name => rename(i, name)"
          />
          <NButton
            size="small"
            quaternary
            :disabled="disabled"
            :aria-label="$t('common.delete')"
            :title="$t('common.delete')"
            @click="update(rows.filter((_, j) => i !== j))"
          >
            <Icon icon="mdi:trash-can-outline" />
          </NButton>
        </div>
        <div class="field-card-source">
          <span class="field-card-ref">↳ {{ $t('workflow.fieldReference') }}</span>
          <SourceSelect
            :value="typeof path === 'string' && path ? path : null"
            :options="sources"
            :disabled="disabled"
            :placeholder="$t('workflow.source')"
            @update:value="
              v =>
                update(
                  v == null ? rows.filter((_, j) => i !== j) : rows.map((entry, j) => (i === j ? [key, v] : entry))
                )
            "
          />
        </div>
        <small v-if="duplicateRow === i" role="alert">{{ $t('workflow.eventKeyDuplicate') }}</small>
        <small v-if="invalidFields?.includes(key)" role="alert">{{ $t('workflow.iterationOutputInvalid') }}</small>
      </div>
      <NButton dashed size="small" :disabled="disabled" @click="add">{{ $t('workflow.addField') }}</NButton>
    </div>
  </NFormItem>
</template>

<style scoped>
.field-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 8px;
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  border-radius: 8px;
}
.field-card.invalid {
  border-color: var(--workflow-danger, #d03050);
}
.field-card-head {
  display: flex;
  align-items: center;
  gap: 6px;
}
.field-card-name {
  flex: 1;
  min-width: 0;
}
.field-card-source {
  display: flex;
  align-items: center;
  gap: 6px;
}
.field-card-ref {
  flex-shrink: 0;
  font-size: 12px;
  opacity: 0.65;
}
.field-card-source :deep(.source-select) {
  flex: 1;
  min-width: 0;
}
.field-card small[role='alert'] {
  font-size: 12px;
  line-height: 1.5;
  color: var(--workflow-danger, #d03050);
}
</style>
