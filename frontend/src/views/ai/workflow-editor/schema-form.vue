<script setup lang="ts">
import { fields, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import type { BindingIssue } from './catalog';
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
  nodeId?: string;
  bindings?: Record<string, { label: string; issue?: BindingIssue }>;
  dragActive?: boolean;
  dropTarget?: { key: string; valid: boolean } | null;
}>();
const emit = defineEmits<{
  change: [value: Values];
  map: [value: Values];
  bind: [key: string, event: MouseEvent];
  unbind: [key: string];
}>();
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
        :data-bind-node="sources ? nodeId : undefined"
        :data-bind-key="sources ? field.key : undefined"
      >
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
        <div v-if="mapping?.[field.key]" class="binding-line">
          <NTag
            size="small"
            :type="bindings?.[field.key]?.issue ? 'error' : 'info'"
            :title="bindings?.[field.key]?.issue ? $t(bindings[field.key].issue!) : String(mapping[field.key])"
          >
            {{ bindings?.[field.key]?.label ?? String(mapping[field.key]) }}
          </NTag>
          <NButton
            v-if="bindings?.[field.key]?.issue"
            size="tiny"
            quaternary
            :disabled="disabled"
            @click="emit('bind', field.key, $event)"
          >
            {{ $t('workflow.bindFix') }}
          </NButton>
          <NButton size="tiny" quaternary :disabled="disabled" @click="emit('unbind', field.key)">
            {{ $t('workflow.unbind') }}
          </NButton>
        </div>
        <small v-if="field.help">{{ field.help }}</small>
        <div v-if="sources" class="source-line">
          <AppSelect
            clearable
            filterable
            tag
            class="source-select"
            :disabled="disabled"
            :placeholder="$t('workflow.source')"
            :value="typeof mapping?.[field.key] === 'string' ? String(mapping[field.key]) : null"
            :options="sources"
            @update:value="v => update(field.key, v, true)"
          />
          <NButton size="small" quaternary :disabled="disabled" @click="emit('bind', field.key, $event)">
            {{ $t('workflow.bind') }}
          </NButton>
        </div>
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
.binding-line {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 4px;
}
.source-line {
  display: flex;
  align-items: center;
  gap: 6px;
}
.source-select {
  flex: 1;
  min-width: 0;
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
