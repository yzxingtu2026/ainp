<script setup lang="ts">
import { fields, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';
import SchemaValue from './schema-value.vue';

const props = defineProps<{
  schema: Schema;
  value: Values;
  conditionSources?: { label: string; value: string }[];
  sources?: { label: string; value: string }[];
  mapping?: Values;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values]; map: [value: Values] }>();
function update(key: string, value: unknown, map = false) {
  const next = { ...(map ? props.mapping : props.value), [key]: value };
  if (value === null || value === undefined) Reflect.deleteProperty(next, key);
  if (map) emit('map', next);
  else emit('change', next);
}
function invalid(field: ReturnType<typeof fields>[number]) {
  if (props.mapping?.[field.key]) return false;
  const value = props.value[field.key];
  return value === undefined ? field.required : !matches(field.spec, value);
}
</script>

<template>
  <NForm :disabled="disabled" label-placement="top">
    <NFormItem
      v-for="field in fields(schema)"
      :key="field.key"
      :data-field-key="field.key"
      :label="field.label"
      :required="field.required"
      :validation-status="invalid(field) ? 'error' : undefined"
    >
      <div class="w-full">
        <template v-if="!mapping?.[field.key]">
          <AppSelect
            v-if="conditionSources && field.key === 'condition' && !field.spec.enum"
            tag
            filterable
            clearable
            :options="conditionSources"
            :disabled="disabled"
            :value="typeof value[field.key] === 'string' ? String(value[field.key]) : null"
            @update:value="v => update(field.key, v)"
          />
          <SchemaValue
            v-else
            :spec="field.spec"
            :value="value[field.key]"
            :disabled="disabled"
            @change="item => update(field.key, item)"
          />
        </template>
        <small v-if="field.help">{{ field.help }}</small>
        <AppSelect
          v-if="sources"
          clearable
          filterable
          tag
          :disabled="disabled"
          :placeholder="$t('workflow.source')"
          :value="typeof mapping?.[field.key] === 'string' ? String(mapping[field.key]) : null"
          :options="sources"
          @update:value="v => update(field.key, v, true)"
        />
      </div>
    </NFormItem>
  </NForm>
</template>

<style>
.field-anchor {
  border-radius: 6px;
  animation: workflow-field-anchor 1.7s ease-out;
}
@keyframes workflow-field-anchor {
  0%,
  60% {
    background-color: rgba(255, 193, 7, 0.28);
  }
  100% {
    background-color: transparent;
  }
}
</style>
