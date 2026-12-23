<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue';
import { editor } from 'monaco-editor/esm/vs/editor/editor.api';
import 'monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution';
import 'monaco-editor/esm/vs/basic-languages/python/python.contribution';
// oxlint-disable-next-line import/default -- Vite virtual worker module
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';
import type { Catalog } from '@/service/api/workflows';
import { isObject, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import { scriptTemplateKey } from '@/utils/workflow/template';
import type { TemplateSample } from '@/utils/workflow/template';
import type { BindingDisplay, PickerOption } from './labels';
import AgentOutput from './agent-output.vue';
import SourceSelect from './source-select.vue';
import SchemaForm from './schema-form.vue';

provide(scriptTemplateKey, true);
const props = defineProps<{
  schema: Schema;
  catalog?: Catalog;
  value: Values;
  disabled?: boolean;
  sources?: PickerOption[];
  templateKeys?: string[];
  display?: (path: string) => BindingDisplay;
  templateSample?: TemplateSample;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const host = ref<HTMLDivElement>();
const field = ref('');
const path = ref<string | null>(null);
const otherFields = computed(() => ({
  ...props.schema,
  properties: Object.fromEntries(
    Object.entries(props.schema.properties ?? {}).filter(([k]) => !['source', 'labels', 'output_schema'].includes(k))
  )
}));
const runners = computed(() => props.catalog?.runners ?? []);
const labelOptions = computed(() =>
  [...new Set(runners.value.flatMap(runner => runner.labels))].sort().map(label => ({ label, value: label }))
);
const labels = computed<string[]>(() => (Array.isArray(props.value.labels) ? props.value.labels : []));
const matching = computed(
  () =>
    runners.value.filter(
      runner =>
        (!props.value.runner_name || runner.name === props.value.runner_name) &&
        labels.value.every(label => runner.labels.includes(label))
    ).length
);
function updateLabels(value: unknown) {
  const next = { ...props.value };
  if (Array.isArray(value) && value.length) next.labels = [...new Set(value)];
  else Reflect.deleteProperty(next, 'labels');
  emit('change', next);
}
const language = computed(() => (props.value.language === 'python' ? 'python' : 'javascript'));
let instance: editor.IStandaloneCodeEditor | undefined;
function addMapping() {
  if (!field.value.trim() || !path.value) return;
  const mapping = isObject(props.value.mapping) ? props.value.mapping : {};
  emit('change', { ...props.value, mapping: { ...mapping, [field.value.trim()]: path.value } });
  field.value = '';
  path.value = null;
}

onMounted(() => {
  if (!host.value) return;
  self.MonacoEnvironment ??= { getWorker: () => new EditorWorker() };
  instance = editor.create(host.value, {
    value: String(props.value.source ?? ''),
    language: language.value,
    automaticLayout: true,
    minimap: { enabled: false },
    readOnly: props.disabled
  });
  instance.onDidChangeModelContent(() => {
    const source = instance?.getValue();
    if (source !== undefined && source !== props.value.source) emit('change', { ...props.value, source });
  });
});
watch(language, value => {
  const model = instance?.getModel();
  if (model) editor.setModelLanguage(model, value);
});
watch(
  () => props.disabled,
  value => instance?.updateOptions({ readOnly: value })
);
watch(
  () => props.value.source,
  value => {
    if (instance && instance.getValue() !== (value ?? '')) instance.setValue(String(value ?? ''));
  }
);
onBeforeUnmount(() => {
  const model = instance?.getModel();
  instance?.dispose();
  model?.dispose();
});
</script>

<template>
  <SchemaForm
    :schema="otherFields"
    :value="value"
    :sources="sources"
    :template-keys="templateKeys ?? ['arguments']"
    :display="display"
    :template-sample="templateSample"
    :disabled="disabled"
    @change="v => emit('change', v)"
  />
  <NFormItem v-if="schema.properties?.labels" :label="schema.properties.labels.title" label-placement="top">
    <div class="w-full">
      <AppSelect
        multiple
        tag
        filterable
        clearable
        :disabled="disabled"
        :options="labelOptions"
        :value="labels"
        :placeholder="$t('workflow.runnerLabelsPlaceholder')"
        @update:value="updateLabels"
      />
      <small>{{ schema.properties.labels.description }}</small>
      <NAlert v-if="!matches(schema.properties.labels, labels)" type="error">
        {{ $t('workflow.runnerLabelsInvalid') }}
      </NAlert>
      <p v-else-if="matching" role="status">{{ $t('workflow.runnerMatches', { count: matching }) }}</p>
      <NAlert v-else type="warning">{{ $t('workflow.runnerNoMatch') }}</NAlert>
    </div>
  </NFormItem>
  <NSpace vertical>
    <NInput v-model:value="field" :placeholder="$t('workflow.keyLabel')" :disabled="disabled" />
    <SourceSelect
      v-model:value="path"
      :options="sources ?? []"
      :placeholder="$t('workflow.source')"
      :disabled="disabled"
    />
    <NButton :disabled="disabled || !field.trim() || !path" @click="addMapping">
      {{ $t('workflow.eventAddMapping') }}
    </NButton>
  </NSpace>
  <NFormItem :label="schema.properties?.source?.title" required>
    <div class="w-full">
      <code class="block mb-2 break-all">
        {{
          language === 'python'
            ? 'from ainp_io import arguments, input, emit'
            : "const { arguments: args, input, emit } = require('ainp_io')"
        }}
      </code>
      <div ref="host" class="h-260px w-full" />
    </div>
  </NFormItem>
  <AgentOutput
    v-if="schema.properties?.output_schema"
    script
    :value="value"
    :disabled="disabled"
    @change="v => emit('change', v)"
  />
</template>
