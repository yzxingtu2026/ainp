<script setup lang="ts">
import { computed, ref } from 'vue';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import type { Schema, Values } from '@/utils/workflow/graph';
import SchemaValue from './schema-value.vue';
import { ExampleError, inferAgentOutput, outputDefinition, scalarTypes } from './agent-output';

const props = defineProps<{ value: Values; disabled?: boolean; script?: boolean }>();
const emit = defineEmits<{ change: [value: Values] }>();
const sample = ref('');
const error = ref('');
const definition = computed(() =>
  outputDefinition(props.script ? { ...props.value, output_mode: 'structured' } : props.value)
);
const structured = computed(() => props.value.output_mode === 'structured');
const options = scalarTypes.map(value => ({ label: value, value }));

function changeMode(mode: unknown) {
  const next = { ...props.value, output_mode: mode };
  Reflect.deleteProperty(next, 'output_schema');
  sample.value = '';
  error.value = '';
  emit('change', next);
}
function updateSchema(schema: unknown) {
  const next = { ...props.value, output_schema: schema };
  if (schema == null) Reflect.deleteProperty(next, 'output_schema');
  emit('change', next);
}
function apply() {
  try {
    const schema = inferAgentOutput(sample.value);
    emit('change', {
      ...props.value,
      ...(!props.script && { output_mode: 'structured' }),
      output_schema: schema
    });
    sample.value = '';
    error.value = '';
  } catch (e) {
    error.value = e instanceof ExampleError ? e.path + ' · ' + $t(`workflow.${e.reason}`) : $t('workflow.agentJSON');
  }
}
const rows = computed(() => {
  const result: { path: string; field: Schema; depth: number }[] = [];
  function walk(field: Schema, path: string, depth: number) {
    if (depth) result.push({ path, field, depth });
    if (field.items) walk(field.items, path + '[]', depth + 1);
    for (const [key, child] of Object.entries(field.properties ?? {}))
      walk(child, path ? path + '.' + key : key, depth + 1);
  }
  if (definition.value) walk(definition.value, '', 0);
  return result;
});
function correct(field: Schema, type: unknown) {
  if (!definition.value || typeof type !== 'string' || !scalarTypes.includes(type)) return;
  const selected = type;
  function update(spec: Schema): Schema {
    if (spec === field) return { ...spec, type: selected };
    if (spec.items) return { ...spec, items: update(spec.items) };
    if (spec.properties)
      return {
        ...spec,
        properties: Object.fromEntries(Object.entries(spec.properties).map(([key, v]) => [key, update(v)]))
      };
    return spec;
  }
  emit('change', { ...props.value, output_schema: update(definition.value) });
}
</script>

<template>
  <NFormItem
    :label="script ? $t('workflow.outputSchema') : $t('workflow.agentOutputMode')"
    :data-field-key="script ? 'output_schema' : 'output_mode'"
  >
    <div class="w-full space-y-2">
      <NRadioGroup v-if="!script" :value="structured ? 'structured' : 'text'" @update:value="changeMode">
        <NRadioButton value="text">{{ $t('workflow.agentText') }}</NRadioButton>
        <NRadioButton value="structured">{{ $t('workflow.agentStructured') }}</NRadioButton>
      </NRadioGroup>
      <small v-if="!script && value.output_mode === undefined" class="block">
        {{ $t('workflow.agentLegacyOutput') }}
      </small>
      <template v-if="script || structured">
        <small class="block">{{ script ? $t('workflow.scriptOutputHint') : $t('workflow.agentRules') }}</small>
        <NInput
          v-model:value="sample"
          :disabled="disabled"
          type="textarea"
          :autosize="{ minRows: 3, maxRows: 10 }"
          :placeholder="$t('workflow.agentExample')"
        />
        <NButton size="small" :disabled="disabled || !sample.trim()" @click="apply">
          {{ $t('workflow.agentInfer') }}
        </NButton>
        <NAlert v-if="error" type="error" role="alert">{{ error }}</NAlert>
        <div
          v-for="row in rows"
          :key="row.path"
          class="output-field"
          :style="{ paddingLeft: (row.depth - 1) * 10 + 'px' }"
        >
          <div class="min-w-0">
            <div v-if="row.field.title">{{ row.field.title }}</div>
            <code>{{ row.path }}</code>
          </div>
          <AppSelect
            v-if="scalarTypes.includes(row.field.type ?? '')"
            class="w-28!"
            size="small"
            :value="row.field.type"
            :options="options"
            :disabled="disabled"
            @update:value="type => correct(row.field, type)"
          />
          <small v-else>{{ row.field.type }}</small>
        </div>
        <SchemaValue
          v-if="script"
          :spec="{ type: 'object' }"
          :value="value.output_schema"
          :disabled="disabled"
          json-only
          @change="updateSchema"
        />
      </template>
    </div>
  </NFormItem>
</template>

<style scoped>
.output-field {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  overflow-wrap: anywhere;
}
code {
  font-size: 12px;
  opacity: 0.75;
}
</style>
