<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { editor } from 'monaco-editor/esm/vs/editor/editor.api';
import 'monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution';
import 'monaco-editor/esm/vs/basic-languages/python/python.contribution';
// oxlint-disable-next-line import/default -- Vite virtual worker module
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker';
import { $t } from '@/locales';
import { isObject } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import AppSelect from '@/components/common/app-select.vue';
import SchemaForm from './schema-form.vue';

const props = defineProps<{
  schema: Schema;
  value: Values;
  disabled?: boolean;
  mappingSources?: { label: string; value: string }[];
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const host = ref<HTMLDivElement>();
const field = ref('');
const path = ref<string | null>(null);
const otherFields = computed(() => ({
  ...props.schema,
  properties: Object.fromEntries(Object.entries(props.schema.properties ?? {}).filter(([k]) => k !== 'source'))
}));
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
  <SchemaForm :schema="otherFields" :value="value" :disabled="disabled" @change="v => emit('change', v)" />
  <NSpace vertical>
    <NInput v-model:value="field" :placeholder="$t('workflow.keyLabel')" :disabled="disabled" />
    <AppSelect
      v-model:value="path"
      tag
      filterable
      :options="mappingSources"
      :placeholder="$t('workflow.source')"
      :disabled="disabled"
    />
    <NButton :disabled="disabled || !field.trim() || !path" @click="addMapping">
      {{ $t('workflow.eventAddMapping') }}
    </NButton>
  </NSpace>
  <NFormItem :label="schema.properties?.source?.title" required>
    <div ref="host" class="h-260px w-full" />
  </NFormItem>
</template>
