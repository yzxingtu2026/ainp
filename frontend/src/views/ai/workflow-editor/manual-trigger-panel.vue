<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import { fields, isObject } from '@/utils/workflow/graph';
import type { MediaKind, Schema, Values } from '@/utils/workflow/graph';
import { inputTypes, validFieldKey } from '@/utils/workflow/manual-input';
import { mediaKinds } from '@/utils/workflow/media-ref';
import { defaultValue } from '@/utils/workflow/schema-value';
import SchemaValue from './schema-value.vue';
import ManualSubfields from './manual-subfields.vue';

const props = defineProps<{ value: Values; disabled?: boolean }>();
const emit = defineEmits<{ change: [config: Values] }>();
const schema = computed(() => (isObject(props.value.input_schema) ? (props.value.input_schema as Schema) : undefined));
const rows = computed(() => fields(schema.value));
const duplicate = ref(-1);
const options = computed(() => [
  ...inputTypes.map(type => ({ label: $t(`workflow.manualTypes.${type}`), value: type })),
  ...mediaKinds.flatMap(kind => [
    { value: kind, label: $t(`workflow.mediaType.${kind}`) },
    { value: `${kind}s`, label: $t(`workflow.mediaType.${kind}s`) }
  ])
]);

function cleanSpec(spec: Schema): Schema {
  const out: Values = {};
  for (const [key, value] of Object.entries(spec)) {
    if (value === undefined) continue;
    if (key === 'properties' && isObject(value))
      out[key] = Object.fromEntries(Object.entries(value).map(([name, child]) => [name, cleanSpec(child as Schema)]));
    else if (key === 'items' && isObject(value)) out[key] = cleanSpec(value as Schema);
    else out[key] = value;
  }
  return out as Schema;
}

function save(next: typeof rows.value) {
  if (props.disabled) return;
  duplicate.value = -1;
  emit(
    'change',
    next.length
      ? {
          input_schema: {
            type: 'object',
            properties: Object.fromEntries(next.map(row => [row.key, cleanSpec(row.spec)])),
            required: next.filter(row => row.required).map(row => row.key)
          }
        }
      : {}
  );
}

function rename(index: number, key: string) {
  if (rows.value.some((row, i) => row.key === key && index !== i)) {
    duplicate.value = index;
    return;
  }
  save(rows.value.map((row, i) => (i === index ? { ...row, key } : row)));
}

function patch(index: number, changes: Partial<Schema>) {
  save(rows.value.map((row, i) => (i === index ? { ...row, spec: { ...row.spec, ...changes } } : row)));
}

function typeValue(spec: Schema) {
  const kind = spec['x-ainp-media'];
  if (kind) return spec.type === 'array' ? `${kind}s` : kind;
  return spec.type ?? 'string';
}

function changeType(index: number, type: string) {
  const reset = {
    default: undefined,
    items: undefined,
    properties: undefined,
    required: undefined,
    minItems: undefined,
    maxItems: undefined,
    'x-ainp-max-bytes': undefined
  };
  const kind = mediaKinds.find(candidate => type === candidate || type === `${candidate}s`) as MediaKind | undefined;
  if (kind) patch(index, { ...reset, type: type === `${kind}s` ? 'array' : 'object', 'x-ainp-media': kind });
  else patch(index, { ...reset, type, 'x-ainp-media': undefined });
}

function subfieldsValue(spec: Schema) {
  if (spec.type === 'array') return { properties: spec.items?.properties ?? {}, required: spec.items?.required ?? [] };
  return { properties: spec.properties ?? {}, required: spec.required ?? [] };
}

function changeSubfields(index: number, value: { properties: Record<string, Schema>; required: string[] }) {
  const spec = rows.value[index].spec;
  const empty = !Object.keys(value.properties).length;
  if (spec.type === 'array')
    patch(index, {
      items: empty
        ? undefined
        : { type: 'object', title: spec.title || '元素', properties: value.properties, required: value.required }
    });
  else patch(index, { properties: empty ? undefined : value.properties, required: empty ? undefined : value.required });
}

function add() {
  let i = rows.value.length + 1;
  while (rows.value.some(row => row.key === 'field' + i)) i++;
  save([
    ...rows.value,
    { key: 'field' + i, label: '', help: undefined, required: false, spec: { type: 'string', title: '' } }
  ]);
}
</script>

<template>
  <NForm :disabled="disabled" label-placement="top">
    <h4>{{ $t('workflow.manualFields') }}</h4>
    <section v-for="(row, i) in rows" :key="i" class="field-card">
      <div class="field-head">
        <NInput
          :value="row.key"
          :disabled="disabled"
          :aria-label="$t('workflow.endFieldName')"
          :placeholder="$t('workflow.endFieldName')"
          @update:value="name => rename(i, name)"
        />
        <AppSelect
          :value="typeValue(row.spec)"
          :aria-label="$t('workflow.manualType')"
          :options="options"
          :disabled="disabled"
          @update:value="type => changeType(i, String(type))"
        />
        <NButton
          quaternary
          :disabled="disabled"
          :aria-label="$t('common.delete')"
          @click="save(rows.filter((_, j) => j !== i))"
        >
          <Icon icon="mdi:trash-can-outline" />
        </NButton>
      </div>
      <small v-if="duplicate === i || !validFieldKey(row.key)" role="alert">
        {{ $t('workflow.manualKeyInvalid') }}
      </small>
      <NFormItem
        :label="$t('workflow.manualTitle')"
        required
        :validation-status="/\p{Script=Han}/u.test(row.spec.title ?? '') ? undefined : 'error'"
      >
        <NInput :value="row.spec.title" @update:value="title => patch(i, { title })" />
      </NFormItem>
      <small v-if="!/\p{Script=Han}/u.test(row.spec.title ?? '')" role="alert">
        {{ $t('workflow.manualTitleInvalid') }}
      </small>
      <NFormItem :label="$t('workflow.manualRequired')">
        <NSwitch
          :value="row.required"
          @update:value="required => save(rows.map((item, j) => (i === j ? { ...item, required } : item)))"
        />
      </NFormItem>
      <template v-if="row.spec.type === 'array'">
        <div class="constraint-row">
          <NFormItem :label="$t('workflow.manualCountMin')">
            <NInputNumber
              :value="row.spec.minItems ?? null"
              :min="0"
              :max="64"
              :disabled="disabled"
              @update:value="value => patch(i, { minItems: value ?? undefined })"
            />
          </NFormItem>
          <NFormItem :label="$t('workflow.manualCountMax')">
            <NInputNumber
              :value="row.spec.maxItems ?? null"
              :min="1"
              :max="64"
              :disabled="disabled"
              @update:value="value => patch(i, { maxItems: value ?? undefined })"
            />
          </NFormItem>
        </div>
      </template>
      <NFormItem v-if="row.spec['x-ainp-media']" :label="$t('workflow.manualMaxBytes')">
        <NInputNumber
          :value="row.spec['x-ainp-max-bytes'] ?? null"
          :min="1"
          :disabled="disabled"
          @update:value="value => patch(i, { 'x-ainp-max-bytes': value ?? undefined })"
        />
      </NFormItem>
      <NFormItem
        v-if="!row.spec['x-ainp-media'] && ['array', 'object'].includes(row.spec.type ?? '')"
        :label="$t(row.spec.type === 'array' ? 'workflow.manualItems' : 'workflow.manualSubfields')"
      >
        <ManualSubfields
          :properties="subfieldsValue(row.spec).properties"
          :required="subfieldsValue(row.spec).required"
          :disabled="disabled"
          @change="value => changeSubfields(i, value)"
        />
      </NFormItem>
      <NFormItem
        v-if="!row.spec['x-ainp-media'] && !row.spec.items && !row.spec.properties"
        :label="$t('workflow.manualDefault')"
      >
        <div class="w-full space-y-2">
          <NSwitch
            :value="row.spec.default !== undefined"
            @update:value="on => patch(i, { default: on ? defaultValue(row.spec) : undefined })"
          />
          <SchemaValue
            v-if="row.spec.default !== undefined"
            :key="row.spec.type"
            :spec="row.spec"
            :value="row.spec.default"
            :json-only="['array', 'object'].includes(row.spec.type ?? '')"
            :disabled="disabled"
            @change="value => patch(i, { default: value })"
          />
        </div>
      </NFormItem>
      <NFormItem :label="$t('workflow.manualDescription')">
        <NInput :value="row.spec.description" @update:value="description => patch(i, { description })" />
      </NFormItem>
    </section>
    <NButton block dashed :disabled="disabled || rows.length >= 32" @click="add">{{ $t('workflow.addField') }}</NButton>
  </NForm>
</template>

<style scoped>
.field-card {
  margin-bottom: 8px;
  padding: 8px;
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  border-radius: 8px;
}
.field-head {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(90px, 1fr) auto;
  gap: 6px;
}
.constraint-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px;
}
[role='alert'] {
  color: rgb(var(--error-color));
}
</style>
