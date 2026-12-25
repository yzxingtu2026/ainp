<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch, watchEffect } from 'vue';
import { Icon } from '@iconify/vue';
import { fields, isObject, matches, readJson, writeJson } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import {
  complexKind,
  convertKind,
  defaultValue,
  entriesValid,
  fromEntries,
  isComplex,
  jsonState,
  kindOf,
  kindSpec,
  moveItem,
  setKey,
  shapeMatches,
  unsupported,
  valueKinds
} from '@/utils/workflow/schema-value';
import type { ValueKind } from '@/utils/workflow/schema-value';
import { templateParts } from '@/utils/workflow/template';
import type { TemplateSample } from '@/utils/workflow/template';
import { $t } from '@/locales';
import ImageSizeField from './image-size-field.vue';
import TemplateInput from './template-input.vue';
import type { BindingDisplay, PickerOption } from './labels';
import AppSelect from '@/components/common/app-select.vue';

defineOptions({ name: 'SchemaValue' });
const MediaField = defineAsyncComponent(() => import('./media-field.vue'));

const props = withDefaults(
  defineProps<{
    spec: Schema;
    value: unknown;
    disabled?: boolean;
    depth?: number;
    jsonOnly?: boolean;
    placeholder?: string;
    templateOptions?: PickerOption[];
    display?: (path: string) => BindingDisplay;
    templateSample?: TemplateSample;
  }>(),
  {
    disabled: false,
    depth: 0,
    placeholder: undefined
  }
);
const emit = defineEmits<{ change: [value: unknown]; valid: [valid: boolean] }>();

const templateMode = ref(false);
const templateChoice = computed(() =>
  Boolean(
    props.spec.generation?.allowTemplate &&
    (props.spec.enum || props.spec.generation.imageSizes) &&
    props.templateOptions
  )
);
const hasVariable = computed(
  () => typeof props.value === 'string' && templateParts(props.value).some(part => part.path)
);
const editingTemplate = computed(() => templateChoice.value && (templateMode.value || hasVariable.value));
function toggleTemplate() {
  templateMode.value = !editingTemplate.value;
  if (!templateMode.value && (hasVariable.value || (props.spec.enum && !props.spec.enum.includes(props.value))))
    commit(undefined);
}
const complex = computed(() => isComplex(props.spec));
const forcedJson = computed(() => unsupported(props.spec));
const kind = computed(() => complexKind(props.spec));
const initialMode = () =>
  props.jsonOnly || forcedJson.value || !shapeMatches(props.spec, props.value) ? 'json' : 'structured';
const mode = ref<'structured' | 'json'>(initialMode());
const expanded = ref(props.depth < 1);
const jsonText = ref(props.value === undefined ? '' : writeJson(props.value, true));
const json = computed(() => jsonState(jsonText.value));
const freeObject = computed(() => kind.value === 'object' && !props.spec.properties);
const listSpec = computed(() => props.spec.items ?? {});
const subFields = computed(() => fields(props.spec));
const objectValue = computed<Values>(() => (isObject(props.value) ? props.value : {}));
const items = computed<unknown[]>(() => (Array.isArray(props.value) ? props.value : []));
const kindOptions = valueKinds.map(item => ({ label: item, value: item }));
const rows = ref<{ id: number; key: string; value: unknown }[]>([]);
const rowsValid = computed(() => entriesValid(rows.value));
const canStructured = computed(() => json.value.status !== 'invalid' && shapeMatches(props.spec, json.value.value));
const childValidity = ref<Record<string, boolean>>({});
watchEffect(() => {
  const children = freeObject.value
    ? rows.value.map(row => String(row.id))
    : kind.value === 'array'
      ? items.value.map((_, index) => String(index))
      : subFields.value.map(field => field.key);
  const valid =
    mode.value === 'json'
      ? json.value.status !== 'invalid' && (json.value.value === undefined || matches(props.spec, json.value.value))
      : (props.value === undefined || matches(props.spec, props.value)) &&
        children.every(key => childValidity.value[key] !== false) &&
        (!freeObject.value || rowsValid.value);
  emit('valid', valid);
});
let sequence = 0;
let emitted: string | undefined;

function syncRows(value: unknown) {
  rows.value = isObject(value)
    ? Object.entries(value).map(([key, item]) => ({ id: sequence++, key, value: item }))
    : [];
}
syncRows(props.value);

function commit(value: unknown) {
  emitted = writeJson(value);
  emit('change', value);
}

watch(
  () => props.value,
  incoming => {
    const raw = writeJson(incoming);
    if (raw === emitted) return;
    if (mode.value === 'json') {
      const state = jsonState(jsonText.value);
      if (state.status !== 'invalid' && writeJson(state.value) === raw) return;
      jsonText.value = incoming === undefined ? '' : writeJson(incoming, true);
    }
    if (freeObject.value) syncRows(incoming);
    if (mode.value === 'structured' && !shapeMatches(props.spec, incoming)) mode.value = 'json';
  }
);

watch(forcedJson, forced => {
  if (forced) mode.value = 'json';
});

function templateInput(text: string) {
  if (!props.spec.type) scalarInput(text);
  else commit(props.spec.generation?.allowTemplate && !text ? undefined : text);
}

function scalarInput(text: string) {
  if (!text.trim()) return commit(undefined);
  try {
    commit(readJson(text));
  } catch {
    commit(text);
  }
}

function jsonInput(text: string) {
  jsonText.value = text;
  const state = jsonState(text);
  if (state.status === 'invalid') return;
  commit(state.value === null ? undefined : state.value);
}

function setMode(next: 'structured' | 'json') {
  if (next === mode.value) return;
  if (next === 'structured' && !canStructured.value) return;
  if (next === 'json') jsonText.value = props.value === undefined ? '' : writeJson(props.value, true);
  mode.value = next;
}

function updateKey(key: string, item: unknown) {
  commit(setKey(objectValue.value, key, item));
}

function subInvalid(field: ReturnType<typeof fields>[number]) {
  const item = objectValue.value[field.key];
  return item === undefined ? field.required : !matches(field.spec, item);
}

function commitRows() {
  if (rowsValid.value) commit(fromEntries(rows.value));
}

function addRow() {
  rows.value = [...rows.value, { id: sequence++, key: '', value: '' }];
}

function removeRow(id: number) {
  rows.value = rows.value.filter(row => row.id !== id);
  commitRows();
}

function setRowKind(row: { value: unknown }, next: ValueKind) {
  row.value = convertKind(row.value, next);
  commitRows();
}

function setItem(index: number, item: unknown) {
  const next = [...items.value];
  next[index] = item;
  commit(next);
}

function setItemKind(index: number, next: ValueKind) {
  setItem(index, convertKind(items.value[index], next));
}

function addItem() {
  commit([...items.value, defaultValue(listSpec.value)]);
}

function removeItem(index: number) {
  commit(items.value.filter((_, position) => position !== index));
}

function move(index: number, offset: number) {
  commit(moveItem(items.value, index, offset));
}

function clear() {
  commit(undefined);
  rows.value = [];
  jsonText.value = '';
}

function empty() {
  commit(kind.value === 'array' ? [] : {});
}
</script>

<template>
  <MediaField
    v-if="spec.generation?.bindList || (spec['x-ainp-media'] && complex)"
    :spec="spec"
    :value="value"
    :disabled="disabled"
    :options="templateOptions"
    :display="display"
    @change="commit"
    @valid="emit('valid', $event)"
  />
  <div v-else-if="!complex" class="schema-value">
    <ImageSizeField
      v-if="spec.generation?.imageSizes && !editingTemplate"
      :choices="spec.generation.imageSizes"
      :value="value"
      :disabled="disabled"
      @change="commit"
    />
    <AppSelect
      v-else-if="spec.enum && !editingTemplate"
      clearable
      :disabled="disabled"
      :value="spec.enum.indexOf(value) < 0 ? null : spec.enum.indexOf(value)"
      :placeholder="spec.generation?.alias ? $t('workflow.tenantModel') : undefined"
      :options="
        spec.enum.map((option, index) => ({
          label:
            spec['x-ainp-enum-labels']?.[index] ??
            spec.generation?.labels?.[index] ??
            (typeof option === 'boolean'
              ? $t(option ? 'workflow.generationOn' : 'workflow.generationOff')
              : String(option)),
          value: index
        }))
      "
      @update:value="index => commit(typeof index === 'number' ? spec.enum?.[index] : undefined)"
    />
    <NSwitch v-else-if="spec.type === 'boolean'" :value="value === true" @update:value="flag => commit(flag)" />
    <NInput
      v-else-if="spec.type === 'integer'"
      :input-props="{ inputmode: 'numeric' }"
      :value="String(value ?? '')"
      @update:value="scalarInput"
    />
    <NInputNumber
      v-else-if="spec.type === 'number' && typeof value !== 'bigint'"
      :value="typeof value === 'number' ? Number(value) : null"
      :min="spec.minimum"
      :max="spec.maximum"
      @update:value="num => commit(num ?? undefined)"
    />
    <TemplateInput
      v-else-if="
        (templateOptions?.length || (templateOptions && (spec['x-ainp-multiline'] || editingTemplate))) &&
          (spec.type === 'string' || (!spec.type && (value == null || typeof value === 'string')))
      "
      :options="templateOptions"
      :display="display"
      :value="String(value ?? '')"
      :disabled="disabled"
      :multiline="spec['x-ainp-multiline']"
      :sample="templateSample"
      @change="templateInput"
    />
    <NInput
      v-else-if="spec.type === 'string'"
      :type="spec['x-ainp-multiline'] ? 'textarea' : 'text'"
      :autosize="spec['x-ainp-multiline'] ? { minRows: 3, maxRows: 12 } : undefined"
      :value="String(value ?? '')"
      :placeholder="placeholder"
      @update:value="text => commit(text)"
    />
    <NInput
      v-else
      type="textarea"
      placeholder="{}"
      :value="typeof value === 'string' ? String(value) : writeJson(value, true)"
      @update:value="scalarInput"
    />
    <NButton
      v-if="templateChoice"
      class="generation-template"
      size="tiny"
      text
      :disabled="disabled"
      @click="toggleTemplate"
    >
      {{ $t(editingTemplate ? 'workflow.imageChoices' : 'workflow.imageTemplate') }}
    </NButton>
  </div>
  <div v-else class="schema-value complex">
    <header class="head">
      <NButton size="tiny" quaternary class="toggle" @click="expanded = !expanded">
        <Icon :icon="expanded ? 'mdi:chevron-down' : 'mdi:chevron-right'" />
      </NButton>
      <small class="kind">{{ kind }}</small>
      <span class="spacer" />
      <NButton v-if="value !== undefined" size="tiny" quaternary type="error" :disabled="disabled" @click="clear">
        {{ $t('workflow.clearValue') }}
      </NButton>
      <NButton
        size="tiny"
        secondary
        class="mode-structured"
        :type="mode === 'structured' ? 'primary' : 'default'"
        :disabled="jsonOnly || forcedJson || !canStructured"
        :title="forcedJson ? $t('workflow.schemaUnsupported') : canStructured ? undefined : $t('workflow.jsonInvalid')"
        @click="setMode('structured')"
      >
        {{ $t('workflow.structured') }}
      </NButton>
      <NButton
        size="tiny"
        secondary
        class="mode-json"
        :type="mode === 'json' ? 'primary' : 'default'"
        @click="setMode('json')"
      >
        {{ $t('workflow.jsonMode') }}
      </NButton>
    </header>
    <div v-show="expanded" class="body">
      <template v-if="mode === 'json'">
        <NInput
          type="textarea"
          class="json-source"
          :disabled="disabled"
          :value="jsonText"
          :status="json.status === 'invalid' ? 'error' : undefined"
          :placeholder="kind === 'array' ? '[]' : '{}'"
          :autosize="{ minRows: 3, maxRows: 12 }"
          @update:value="jsonInput"
        />
        <small v-if="json.status === 'invalid'" class="error">{{ $t('workflow.jsonInvalid') }}</small>
        <small v-else-if="!shapeMatches(spec, json.value)" class="error">{{ $t('workflow.typeMismatch') }}</small>
        <small v-if="forcedJson && !jsonOnly" class="help">{{ $t('workflow.schemaUnsupported') }}</small>
      </template>
      <template v-else-if="kind === 'object' && spec.properties">
        <NFormItem
          v-for="field in subFields"
          :key="field.key"
          :label="field.label"
          :required="field.required"
          :validation-status="subInvalid(field) ? 'error' : undefined"
        >
          <div class="w-full">
            <SchemaValue
              :spec="field.spec"
              :value="objectValue[field.key]"
              :depth="depth + 1"
              :template-options="templateOptions"
              :display="display"
              :template-sample="templateSample"
              :disabled="disabled"
              @change="item => updateKey(field.key, item)"
              @valid="
                valid => {
                  childValidity[field.key] = valid;
                }
              "
            />
            <small v-if="field.help">{{ field.help }}</small>
          </div>
        </NFormItem>
        <div v-if="value === undefined" class="actions">
          <NButton size="tiny" dashed :disabled="disabled" @click="empty">{{ $t('workflow.emptyObject') }}</NButton>
        </div>
      </template>
      <template v-else-if="kind === 'object'">
        <div v-for="row in rows" :key="row.id" class="row">
          <NInput
            size="small"
            class="key"
            :value="row.key"
            :placeholder="$t('workflow.keyLabel')"
            :status="row.key === '' || rows.filter(item => item.key === row.key).length > 1 ? 'error' : undefined"
            @update:value="
              text => {
                row.key = text;
                commitRows();
              }
            "
          />
          <AppSelect
            size="small"
            class="kind-select"
            :value="kindOf(row.value)"
            :options="kindOptions"
            :disabled="disabled"
            @update:value="next => setRowKind(row, next as ValueKind)"
          />
          <div class="grow">
            <SchemaValue
              :spec="kindSpec(kindOf(row.value))"
              :value="row.value"
              :depth="depth + 1"
              :template-options="templateOptions"
              :display="display"
              :template-sample="templateSample"
              :disabled="disabled"
              @valid="
                valid => {
                  childValidity[String(row.id)] = valid;
                }
              "
              @change="
                item => {
                  row.value = item;
                  commitRows();
                }
              "
            />
          </div>
          <NButton
            size="tiny"
            quaternary
            type="error"
            :disabled="disabled"
            :title="$t('common.delete')"
            @click="removeRow(row.id)"
          >
            <Icon icon="mdi:delete-outline" />
          </NButton>
        </div>
        <small v-if="!rowsValid" class="error">{{ $t('workflow.duplicateKey') }}</small>
        <div class="actions">
          <NButton size="tiny" dashed class="add-row" :disabled="disabled" @click="addRow">
            {{ $t('workflow.addField') }}
          </NButton>
          <NButton v-if="value === undefined" size="tiny" dashed :disabled="disabled" @click="empty">
            {{ $t('workflow.emptyObject') }}
          </NButton>
        </div>
      </template>
      <template v-else>
        <div v-for="(item, index) in items" :key="index" class="row">
          <small class="index">{{ index + 1 }}</small>
          <AppSelect
            v-if="!spec.items"
            size="small"
            class="kind-select"
            :value="kindOf(item)"
            :options="kindOptions"
            :disabled="disabled"
            @update:value="next => setItemKind(index, next as ValueKind)"
          />
          <div class="grow">
            <SchemaValue
              :spec="spec.items ?? kindSpec(kindOf(item))"
              :value="item"
              :depth="depth + 1"
              :template-options="templateOptions"
              :display="display"
              :template-sample="templateSample"
              :disabled="disabled"
              @change="next => setItem(index, next)"
              @valid="
                valid => {
                  childValidity[String(index)] = valid;
                }
              "
            />
          </div>
          <NButton
            size="tiny"
            quaternary
            :disabled="disabled || index === 0"
            :title="$t('workflow.moveUp')"
            @click="move(index, -1)"
          >
            <Icon icon="mdi:arrow-up" />
          </NButton>
          <NButton
            size="tiny"
            quaternary
            :disabled="disabled || index === items.length - 1"
            :title="$t('workflow.moveDown')"
            @click="move(index, 1)"
          >
            <Icon icon="mdi:arrow-down" />
          </NButton>
          <NButton
            size="tiny"
            quaternary
            type="error"
            :disabled="disabled"
            :title="$t('common.delete')"
            @click="removeItem(index)"
          >
            <Icon icon="mdi:delete-outline" />
          </NButton>
        </div>
        <small v-if="value === undefined" class="help">{{ $t('workflow.unset') }}</small>
        <small v-else-if="!items.length" class="help">{{ $t('workflow.noItems') }}</small>
        <div class="actions">
          <NButton size="tiny" dashed class="add-item" :disabled="disabled" @click="addItem">
            {{ $t('workflow.addItem') }}
          </NButton>
          <NButton v-if="value === undefined" size="tiny" dashed :disabled="disabled" @click="empty">
            {{ $t('workflow.emptyArray') }}
          </NButton>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.schema-value {
  width: 100%;
}
.complex {
  padding: 6px 8px;
  border: 1px solid #8993a540;
  border-radius: 6px;
}
.head {
  display: flex;
  align-items: center;
  gap: 4px;
}
.kind {
  opacity: 0.65;
}
.spacer {
  flex: 1;
}
.body {
  padding-top: 6px;
}
.complex .body {
  padding-left: 10px;
  margin-left: 8px;
  border-left: 1px solid #8993a540;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: 6px;
  margin-bottom: 6px;
}
.key {
  flex-shrink: 0;
  width: 100px;
}
.kind-select {
  flex-shrink: 0;
  width: 80px;
}
.grow {
  flex: 1 1 120px;
  min-width: 100px;
}
.index {
  width: 18px;
  padding-top: 6px;
  text-align: right;
  opacity: 0.6;
}
.actions {
  display: flex;
  gap: 6px;
  margin-top: 4px;
}
.error {
  display: block;
  color: rgb(var(--error-color));
}
.help {
  display: block;
  opacity: 0.65;
}
</style>
