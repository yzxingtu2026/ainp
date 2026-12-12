<script setup lang="ts">
import { fields, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import type { BindingDisplay, PickerOption } from './labels';
import SmartField from './smart-field.vue';

const props = defineProps<{
  schema: Schema;
  value: Values;
  conditionSources?: PickerOption[];
  sources?: PickerOption[];
  mapping?: Values;
  disabled?: boolean;
  nodeId?: string;
  bindings?: Record<string, BindingDisplay>;
  dragActive?: boolean;
  dropTarget?: { key: string; valid: boolean } | null;
}>();
const emit = defineEmits<{
  change: [value: Values];
  bind: [key: string, path: string];
  convert: [key: string, path: string];
  unbind: [key: string];
}>();
function update(key: string, value: unknown) {
  const next = { ...props.value, [key]: value };
  if (value === null || value === undefined) Reflect.deleteProperty(next, key);
  emit('change', next);
}
function invalid(field: ReturnType<typeof fields>[number]) {
  if (props.mapping?.[field.key]) return false;
  const value = props.value[field.key];
  return value === undefined ? field.required : !matches(field.spec, value);
}
function dropClass(key: string) {
  if (!props.dragActive || props.dropTarget?.key !== key) return '';
  return props.dropTarget.valid ? 'drop-ok' : 'drop-bad';
}
function fieldOptions(field: ReturnType<typeof fields>[number]) {
  if (field.key === 'condition' && !field.spec.enum && props.conditionSources) return props.conditionSources;
  return props.sources;
}
function bindField(field: ReturnType<typeof fields>[number], path: string, converted = false) {
  if (field.key === 'condition' && !field.spec.enum && props.conditionSources) {
    update(field.key, path);
    return;
  }
  if (converted) emit('convert', field.key, path);
  else emit('bind', field.key, path);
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
      <div
        class="w-full field-drop"
        :class="dropClass(field.key)"
        :data-bind-node="sources ? nodeId : undefined"
        :data-bind-key="sources ? field.key : undefined"
      >
        <SmartField
          :spec="field.spec"
          :value="value[field.key]"
          :path="mapping?.[field.key]"
          :binding="bindings?.[field.key]"
          :options="fieldOptions(field)"
          :disabled="disabled"
          @change="item => update(field.key, item)"
          @bind="path => bindField(field, path)"
          @convert="path => bindField(field, path, true)"
          @unbind="emit('unbind', field.key)"
        />
        <small v-if="field.help">{{ field.help }}</small>
      </div>
    </NFormItem>
  </NForm>
</template>

<style>
.field-anchor {
  border-radius: 6px;
  animation: workflow-field-anchor 1.7s ease-out;
}
.field-drop {
  border-radius: 6px;
}
.field-drop.drop-ok {
  background-color: rgba(36, 136, 102, 0.16);
  outline: 1px solid #248866;
}
.field-drop.drop-bad {
  background-color: rgba(208, 48, 80, 0.12);
  outline: 1px dashed #d03050;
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
