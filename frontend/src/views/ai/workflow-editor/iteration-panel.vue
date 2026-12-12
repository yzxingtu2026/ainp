<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Values } from '@/utils/workflow/graph';
import { isObject } from '@/utils/workflow/graph';
import type { iterationIssue} from './catalog';
import { invalidOutputFields, scopedBody } from './catalog';
import { bindingDisplay, pickerTree } from './labels';
import EndPanel from './end-panel.vue';
import SmartField from './smart-field.vue';

const props = defineProps<{
  graph: Graph;
  node: GraphNode;
  catalog: Catalog;
  issue?: ReturnType<typeof iterationIssue>;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const sources = computed(() => pickerTree(props.graph, props.catalog, props.node.id));
const body = computed(() => scopedBody(props.graph, props.node, props.catalog));
const outputs = computed(() => pickerTree(body.value, props.catalog, null));
const invalidFields = computed(() =>
  invalidOutputFields(body.value, props.catalog, isObject(props.node.config.output) ? props.node.config.output : {})
);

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
    @change="update('output', $event.mapping)"
  />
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
