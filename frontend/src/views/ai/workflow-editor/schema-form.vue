<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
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
  referenceOnly?: boolean;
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
function fieldLabel(field: ReturnType<typeof fields>[number]) {
  const sizes = field.spec.generation?.imageSizes;
  if (sizes) return $t(sizes.some(item => item.custom) ? 'workflow.imageRatio' : 'workflow.imageTier');
  if (field.key === 'aspect_ratio' && field.spec.generation) return $t('workflow.imageRatio');
  return field.label;
}
function invalid(field: ReturnType<typeof fields>[number]) {
  if (field.spec.generation?.conflict) return true;
  if (props.mapping?.[field.key]) return false;
  const value = props.value[field.key];
  return value === undefined ? field.required : !matches(field.spec, value);
}
const groups = computed(() => {
  const all = fields(props.schema);
  const basic = all.filter(field => !field.spec.generation?.advanced);
  const advanced = all.filter(field => field.spec.generation?.advanced);
  return [{ advanced: false, fields: basic }, ...(advanced.length ? [{ advanced: true, fields: advanced }] : [])];
});
function docLinks(spec: Schema) {
  const links = spec['x-ainp-doc-link'];
  return Array.isArray(links)
    ? links.filter(
        link => typeof link?.label === 'string' && typeof link.url === 'string' && /^https:\/\//i.test(link.url)
      )
    : [];
}
function fieldHelp(spec: Schema) {
  return docLinks(spec)
    .reduce((help, link) => help.replace(link.label + ' ' + link.url, ''), spec.description ?? '')
    .trim();
}
function dropClass(key: string) {
  if (!props.dragActive || props.dropTarget?.key !== key) return '';
  return props.dropTarget.valid ? 'drop-ok' : 'drop-bad';
}
</script>

<template>
  <NForm :disabled="disabled" label-placement="top">
    <component
      :is="group.advanced ? 'details' : 'div'"
      v-for="group in groups"
      :key="String(group.advanced)"
      :open="group.advanced && group.fields.some(invalid) ? true : undefined"
    >
      <summary v-if="group.advanced" class="generation-advanced">{{ $t('workflow.imageAdvanced') }}</summary>
      <NFormItem
        v-for="field in group.fields"
        :key="field.key"
        :data-field-key="field.key"
        :label="fieldLabel(field)"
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
            :reference-only="referenceOnly"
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
          <template v-if="field.spec.generation">
            <small v-if="field.spec.generation.dynamic">{{ $t('workflow.runtimeModel') }}</small>
            <div v-if="field.spec.generation.modes?.length" class="generation-modes">
              <small v-for="mode in field.spec.generation.modes" :key="mode.title">
                {{ mode.title }}
                <template v-if="mode.max_images">{{ mode.min_images }}–{{ mode.max_images }}</template>
                {{ mode.roles?.join(' + ') }}
                <template v-if="mode.ratio === 'omit'">{{ $t('workflow.frameRatio') }}</template>
                <template v-else-if="mode.ratio">ratio={{ mode.ratio }}</template>
              </small>
            </div>
            <small v-if="field.spec.default !== undefined && !field.spec.generation.imageSizes">
              {{
                $t('workflow.generationDefault', {
                  value:
                    typeof field.spec.default === 'boolean'
                      ? $t(field.spec.default ? 'workflow.generationOn' : 'workflow.generationOff')
                      : String(field.spec.default)
                })
              }}
            </small>
            <div v-if="field.spec.generation.conflict" class="text-error">
              {{ $t('workflow.generationConflict', { value: String(mapping?.[field.key] ?? value[field.key]) }) }}
              <NButton
                v-if="!mapping?.[field.key]"
                size="tiny"
                :disabled="disabled"
                @click="update(field.key, undefined)"
              >
                {{ $t('workflow.clearParameter') }}
              </NButton>
            </div>
          </template>
          <small v-if="field.help">{{ fieldHelp(field.spec) }}</small>
          <a
            v-for="link in docLinks(field.spec)"
            :key="link.url"
            :href="link.url"
            target="_blank"
            rel="noopener noreferrer"
            class="block text-primary underline"
          >
            {{ $t('workflow.voiceList', { provider: link.label }) }}
          </a>
        </div>
      </NFormItem>
    </component>
  </NForm>
</template>

<style>
.generation-advanced {
  cursor: pointer;
  font-weight: 600;
  margin-bottom: 12px;
}
.generation-modes {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 12px;
  margin-top: 4px;
  line-height: 1.5;
}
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
