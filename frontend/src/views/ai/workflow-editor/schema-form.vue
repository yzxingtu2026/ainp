<script setup lang="ts">
import { fields, isObject, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import type { BindingDisplay, PickerOption } from './labels';
import type { TemplateSample } from '@/utils/workflow/template';
import SmartField from './smart-field.vue';

const props = defineProps<{
  schema: Schema;
  value: Values;
  sources?: PickerOption[];
  templateKeys?: string[];
  display?: (path: string) => BindingDisplay;
  mapping?: Values;
  disabled?: boolean;
  nodeId?: string;
  bindings?: Record<string, BindingDisplay>;
  dragActive?: boolean;
  dropTarget?: { key: string; valid: boolean } | null;
  templateSample?: TemplateSample;
}>();
const emit = defineEmits<{
  fieldValid: [key: string, valid: boolean];
  change: [value: Values];
  bind: [key: string, path: string];
  convert: [key: string, path: string];
  unbind: [key: string];
  toTemplate: [key: string, value: string];
}>();
function update(key: string, value: unknown) {
  const next = { ...props.value, [key]: value };
  if (value === null || value === undefined) Reflect.deleteProperty(next, key);
  emit('change', next);
}
// HTTP body accepts any JSON value. Preserve structured editing for loaded
// objects and arrays so their string leaves get the same template controls.
function editorSpec({ key, spec }: ReturnType<typeof fields>[number]) {
  if (key === 'body' && props.templateKeys?.includes(key) && !spec.type) {
    if (Array.isArray(props.value[key])) return { ...spec, type: 'array' };
    if (isObject(props.value[key])) return { ...spec, type: 'object' };
  }
  return spec;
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
        :data-bind-node="sources && !templateKeys ? nodeId : undefined"
        :data-bind-key="sources && !templateKeys ? field.key : undefined"
      >
        <SmartField
          :spec="editorSpec(field)"
          :value="value[field.key]"
          :path="mapping?.[field.key]"
          :binding="bindings?.[field.key]"
          :options="!templateKeys || templateKeys.includes(field.key) ? sources : undefined"
          :template-only="Boolean(templateKeys)"
          :display="display"
          :sample="templateSample"
          :disabled="disabled"
          @valid="valid => emit('fieldValid', field.key, valid)"
          @change="item => update(field.key, item)"
          @bind="path => emit('bind', field.key, path)"
          @convert="path => emit('convert', field.key, path)"
          @to-template="text => emit('toTemplate', field.key, text)"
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
