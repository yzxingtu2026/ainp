<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Values } from '@/utils/workflow/graph';
import { isObject, upstreamIds } from '@/utils/workflow/graph';
import type { iterationIssue } from './catalog';
import { arraySpec, invalidOutputFields, pathSchema, scopedBody } from './catalog';
import { bindingDisplay, pickerTree } from './labels';
import EndPanel from './end-panel.vue';
import SmartField from './smart-field.vue';
import AppSelect from '@/components/common/app-select.vue';

const props = defineProps<{
  graph: Graph;
  node: GraphNode;
  catalog: Catalog;
  issue?: ReturnType<typeof iterationIssue>;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const sources = computed(() => pickerTree(props.graph, props.catalog, props.node.id));
const variableSources = computed(() => {
  const reachable = upstreamIds(props.graph, props.node.id);
  return [
    ...sources.value.filter(option => option.key === '$input'),
    ...pickerTree(props.graph, props.catalog, null).filter(option =>
      reachable.has(option.key.slice('$nodes/'.length).replaceAll('~1', '/').replaceAll('~0', '~'))
    )
  ];
});
const body = computed(() => scopedBody(props.graph, props.node, props.catalog));
const outputs = computed(() => pickerTree(body.value, props.catalog, null));
const invalidFields = computed(() =>
  invalidOutputFields(body.value, props.catalog, isObject(props.node.config.output) ? props.node.config.output : {})
);
const outputFields = computed(() => Object.keys(isObject(props.node.config.output) ? props.node.config.output : {}));
const modes = computed(() => (isObject(props.node.config.output_modes) ? props.node.config.output_modes : {}));
const variables = computed(() => (isObject(props.node.config.variables) ? props.node.config.variables : {}));
const variableOutputs = computed(() =>
  isObject(props.node.config.variable_outputs) ? props.node.config.variable_outputs : {}
);
const variableRows = computed(() => Object.entries(variables.value));
function flattenAllowed(field: string) {
  const output = isObject(props.node.config.output) ? props.node.config.output : {};
  const source = pathSchema(body.value, props.catalog, output[field]);
  return !source?.type || arraySpec(source);
}

function changeVariable(name: string, patch: Values) {
  if (props.disabled) return;
  const current = isObject(variables.value[name]) ? variables.value[name] : {};
  update('variables', { ...variables.value, [name]: { ...current, ...patch } });
}
function addVariable() {
  let i = 1;
  while ('variable' + i in variables.value) i++;
  update('variables', { ...variables.value, ['variable' + i]: { type: 'string', initial: '' } });
}
function deleteVariable(name: string) {
  if (props.disabled) return;
  emit('change', {
    ...props.node.config,
    variables: Object.fromEntries(Object.entries(variables.value).filter(([key]) => key !== name)),
    variable_outputs: Object.fromEntries(Object.entries(variableOutputs.value).filter(([, target]) => target !== name))
  });
}
function setInitial(name: string, text: string) {
  try {
    changeVariable(name, { initial: JSON.parse(text), source: '' });
  } catch {
    window.$message?.warning($t('workflow.iterationOutputInvalid'));
  }
}
function setInitialSource(name: string, value: string | null) {
  changeVariable(name, { source: value ?? '', initial: null });
}

function update(key: string, value: unknown) {
  if (!props.disabled) emit('change', { ...props.node.config, [key]: value });
}
</script>

<template>
  <NFormItem
    data-field-key="input"
    :label="$t('workflow.iterationInput')"
    :feedback="issue === 'workflow.iterationInputInvalid' ? $t(issue) : undefined"
    :validation-status="issue === 'workflow.iterationInputInvalid' ? 'error' : undefined"
  >
    <SmartField
      :spec="{ type: 'string' }"
      reference-only
      value=""
      :path="node.config.input"
      :options="sources"
      :binding="bindingDisplay(graph, catalog, node.id, node.config.input, { type: 'array' })"
      :disabled="disabled"
      @bind="update('input', $event)"
      @convert="update('input', $event)"
      @unbind="update('input', '')"
    />
  </NFormItem>
  <EndPanel
    :value="{ mapping: node.config.output }"
    :sources="outputs"
    :invalid-fields="invalidFields"
    :disabled="disabled"
    :label="$t('workflow.iterationOutput')"
    @change="
      value => {
        if (disabled) return;
        const nextModes = Object.fromEntries(
          Object.entries(isObject(value.mapping) ? value.mapping : {}).map(([key, path]) => {
            const old = Object.entries(isObject(node.config.output) ? node.config.output : {}).find(
              ([, current]) => current === path
            );
            return [key, modes[key] ?? (old ? modes[old[0]] : undefined) ?? 'collect'];
          })
        );
        emit('change', { ...node.config, output: value.mapping, output_modes: nextModes });
      }
    "
  />
  <NFormItem v-for="field in outputFields" :key="field" :label="field">
    <AppSelect
      :value="String(modes[field] ?? 'collect')"
      :disabled="disabled"
      :options="[
        { label: $t('workflow.iterationCollect'), value: 'collect' },
        { label: $t('workflow.iterationFlatten'), value: 'flatten', disabled: !flattenAllowed(field) },
        { label: $t('workflow.iterationFirst'), value: 'first_non_null' },
        { label: $t('workflow.iterationLast'), value: 'last_non_null' }
      ]"
      @update:value="value => update('output_modes', { ...modes, [field]: value })"
    />
    <small class="text-xs opacity-70">
      {{
        String(pathSchema(body, catalog, isObject(node.config.output) ? node.config.output[field] : '')?.type ?? 'any')
      }}
    </small>
  </NFormItem>
  <NFormItem :label="$t('workflow.iterationVariables')">
    <div class="w-full space-y-2">
      <div v-for="[name, declaration] in variableRows" :key="name" class="space-y-1 rounded border p-2">
        <div class="flex gap-2">
          <NInput
            :default-value="name"
            :disabled="disabled"
            @change="
              next => {
                if (!next || next === name || next in variables) return;
                const renamed = Object.fromEntries(
                  Object.entries(variables).map(([key, value]) => [key === name ? next : key, value])
                );
                const exports = Object.fromEntries(
                  Object.entries(variableOutputs).map(([key, value]) => [key, value === name ? next : value])
                );
                emit('change', { ...node.config, variables: renamed, variable_outputs: exports });
              }
            "
          />
          <AppSelect
            :value="isObject(declaration) ? String(declaration.type) : 'string'"
            :disabled="disabled"
            :options="['string', 'number', 'boolean', 'object', 'array'].map(value => ({ label: value, value }))"
            @update:value="value => changeVariable(name, { type: value })"
          />
          <NButton :disabled="disabled" @click="deleteVariable(name)">{{ $t('common.delete') }}</NButton>
        </div>
        <NCheckbox
          :checked="isObject(declaration) && Boolean(declaration.nullable)"
          :disabled="disabled"
          @update:checked="value => changeVariable(name, { nullable: value })"
        >
          {{ $t('workflow.iterationNullable') }}
        </NCheckbox>
        <NInput
          :default-value="JSON.stringify(isObject(declaration) ? (declaration.initial ?? null) : null)"
          :disabled="disabled"
          :placeholder="$t('workflow.iterationInitial')"
          @change="value => setInitial(name, value)"
        />
        <SourceSelect
          :value="isObject(declaration) && typeof declaration.source === 'string' ? declaration.source : null"
          :options="variableSources"
          :disabled="disabled"
          :placeholder="$t('workflow.iterationInitialSource')"
          @update:value="setInitialSource(name, $event)"
        />
        <NInput
          :default-value="String(Object.entries(variableOutputs).find(([, target]) => target === name)?.[0] ?? '')"
          :disabled="disabled"
          :placeholder="$t('workflow.iterationExport')"
          @change="
            value => {
              const next = Object.fromEntries(Object.entries(variableOutputs).filter(([, target]) => target !== name));
              if (value) next[value] = name;
              update('variable_outputs', next);
            }
          "
        />
      </div>
      <NButton dashed size="small" :disabled="disabled" @click="addVariable">
        {{ $t('workflow.iterationAddVariable') }}
      </NButton>
    </div>
  </NFormItem>
  <NFormItem :label="$t('workflow.iterationLimit')">
    <NInputNumber
      :min="1"
      :max="1000"
      :precision="0"
      :disabled="disabled"
      :value="Number(node.config.max_iterations ?? 100)"
      @update:value="update('max_iterations', $event ?? 100)"
    />
  </NFormItem>
  <NFormItem :label="$t('workflow.iterationError')">
    <NRadioGroup
      :value="String(node.config.on_item_error ?? 'fail')"
      :disabled="disabled"
      @update:value="update('on_item_error', $event)"
    >
      <NRadioButton value="fail">{{ $t('workflow.iterationFail') }}</NRadioButton>
      <NRadioButton value="skip">{{ $t('workflow.iterationSkip') }}</NRadioButton>
    </NRadioGroup>
  </NFormItem>
  <NAlert v-if="issue && issue !== 'workflow.iterationInputInvalid'" type="warning">{{ $t(issue) }}</NAlert>
</template>
