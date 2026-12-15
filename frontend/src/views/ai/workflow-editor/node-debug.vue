<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Run } from '@/service/api/workflows';
import type { Graph, Values } from '@/utils/workflow/graph';
import { isObject, readJson, writeJson } from '@/utils/workflow/graph';
import { debugParents, debugPrefill } from '@/utils/workflow/node-debug';
import { renderTemplatePreview, templateFields } from '@/utils/workflow/template';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { describe } from './catalog';
import { manualInput } from '@/utils/workflow/manual-input';
import RunInput from './run-input.vue';
import SchemaValue from './schema-value.vue';

const props = defineProps<{
  code: string;
  nodeId: string;
  graph: Graph;
  catalog: Catalog;
  disabled: boolean;
  prepare: () => Promise<number | false>;
}>();
const emit = defineEmits<{ started: [run: Run] }>();
const { hasAuth } = useAuth();
const parents = computed(() => debugParents(props.graph, props.nodeId));
const form = ref<Values>({ input: {} }),
  upstream = ref<Values>({}),
  inputValid = ref(true);
const busy = ref(false),
  filling = ref(false),
  noHistory = ref(false);
const upstreamValid = ref<Record<string, boolean>>({});
const mocksValid = computed(() => parents.value.every(node => upstreamValid.value[node.id] !== false));
const previews = computed(() => {
  const target = props.graph.nodes.find(node => node.id === props.nodeId);
  if (!target) return [];
  const sample = { input: form.value.input, nodes: upstream.value };
  const rows: { field: string; text?: string }[] = [];
  function collect(value: unknown, field: string) {
    if (typeof value === 'string') {
      if (value.includes('${')) rows.push({ field, text: renderTemplatePreview(value, sample) });
    } else if (Array.isArray(value)) {
      value.forEach((item, index) => collect(item, `${field}[${index}]`));
    } else if (isObject(value)) {
      for (const [key, child] of Object.entries(value)) collect(child, `${field}.${key}`);
    }
  }
  for (const [owner, key] of templateFields(target.type, target.config)) collect(owner[key], key);
  return rows;
});
let disposed = false;
let key = crypto.randomUUID(),
  payload = '';
async function prefill() {
  if (filling.value || busy.value || !hasAuth('workflow.node_run_latest')) return;
  filling.value = true;
  try {
    const ids = parents.value.map(node => node.id);
    const rows = await Promise.all([props.nodeId, ...ids].map(id => workflows.nodeLatest(props.code, id)));
    if (disposed || rows.some(row => row.error)) return;
    const filled = debugPrefill(
      rows[0].data,
      rows.slice(1).map(row => row.data),
      ids
    );
    // Keep large integers and detach values from the response objects.
    form.value = readJson(writeJson({ input: filled.input })) as Values;
    upstream.value = readJson(writeJson(filled.upstream)) as Values;
    noHistory.value = !filled.found;
  } finally {
    filling.value = false;
  }
}
async function start() {
  if (
    props.disabled ||
    !hasAuth('workflow.update') ||
    busy.value ||
    filling.value ||
    !inputValid.value ||
    !mocksValid.value ||
    !isObject(form.value.input)
  )
    return;
  busy.value = true;
  try {
    const revision = await props.prepare();
    if (!revision || disposed) {
      busy.value = false;
      return;
    }
    const current = writeJson({ revision, input: form.value.input, upstream: upstream.value });
    if (current !== payload) {
      key = crypto.randomUUID();
      payload = current;
    }
    const { data } = await workflows.nodeDebug(
      props.code,
      props.nodeId,
      revision,
      form.value.input,
      upstream.value,
      key
    );
    if (!data || disposed) {
      busy.value = false;
      return;
    }
    key = crypto.randomUUID();
    busy.value = false;
    emit('started', data);
  } catch (error) {
    busy.value = false;
    throw error;
  }
}
onMounted(() => void prefill());
onScopeDispose(() => {
  disposed = true;
});
</script>

<template>
  <div class="node-debug-form" data-testid="node-debug-form">
    <NAlert type="warning">{{ $t('workflow.nodeDebugWarning') }}</NAlert>
    <NButton
      class="prefill"
      size="small"
      :loading="filling"
      :disabled="busy || !hasAuth('workflow.node_run_latest')"
      @click="prefill"
    >
      {{ $t('workflow.nodeDebugPrefill') }}
    </NButton>
    <NAlert v-if="noHistory" type="info">{{ $t('workflow.nodeDebugNoHistory') }}</NAlert>
    <NForm :disabled="busy || filling || disabled">
      <RunInput
        :contract="manualInput(graph)"
        :catalog="catalog"
        :value="form"
        @change="form = $event"
        @valid="inputValid = $event"
      />
      <section v-for="parent in parents" :key="parent.id">
        <h4>{{ describe(parent, catalog).title }} · {{ parent.id }}</h4>
        <SchemaValue
          :spec="describe(parent, catalog, graph).output ?? {}"
          :value="upstream[parent.id]"
          @valid="
            valid => {
              upstreamValid[parent.id] = valid;
            }
          "
          @change="
            value => {
              upstream = { ...upstream, [parent.id]: value };
            }
          "
        />
      </section>
    </NForm>
    <section v-if="previews.length" class="render-preview">
      <h4>{{ $t('workflow.renderPreview') }}</h4>
      <div v-for="row in previews" :key="row.field" class="preview-row">
        <small>{{ row.field }}</small>
        <pre v-if="row.text !== undefined">{{ row.text }}</pre>
        <small v-else class="preview-missing">{{ $t('workflow.renderPreviewUnavailable') }}</small>
      </div>
    </section>
    <NButton
      class="execute"
      type="primary"
      size="small"
      data-testid="node-debug-run"
      :loading="busy"
      :disabled="disabled || filling || !inputValid || !mocksValid || !hasAuth('workflow.update')"
      @click="start"
    >
      {{ $t('workflow.resultPanel.run') }}
    </NButton>
  </div>
</template>

<style scoped>
section,
.prefill,
.execute {
  margin: 8px 0;
}
h4 {
  font-size: 12px;
  font-weight: 600;
}
.preview-row pre {
  padding: 4px 8px;
  border: 1px solid #8993a540;
  border-radius: 4px;
  font-size: 12px;
  white-space: pre-wrap;
  overflow-wrap: break-word;
}
.preview-missing {
  opacity: 0.65;
}
</style>
