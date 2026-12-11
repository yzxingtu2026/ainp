<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, NodeRun, Run } from '@/service/api/workflows';
import type { Graph, Values } from '@/utils/workflow/graph';
import { isObject, readJson, writeJson } from '@/utils/workflow/graph';
import { debugDuration, debugParents, debugPrefill } from '@/utils/workflow/node-debug';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { describe } from './catalog';
import RunInput from './run-input.vue';
import SchemaValue from './schema-value.vue';
import NodeSnapshot from './node-snapshot.vue';

const props = defineProps<{
  code: string;
  nodeId: string;
  graph: Graph;
  catalog: Catalog;
  disabled: boolean;
  prepare: () => Promise<number | false>;
}>();
const emit = defineEmits<{ close: []; started: [run: Run] }>();
const { hasAuth } = useAuth();
const parents = computed(() => debugParents(props.graph, props.nodeId));
const form = ref<Values>({ input: {} }),
  upstream = ref<Values>({}),
  inputValid = ref(true);
const busy = ref(false),
  filling = ref(false),
  noHistory = ref(false),
  run = ref<Run | null>(null),
  record = ref<NodeRun | null>(null);
const resultJson = ref(false);
const upstreamValid = ref<Record<string, boolean>>({});
const mocksValid = computed(() => parents.value.every(node => upstreamValid.value[node.id] !== false));
const duration = computed(() => debugDuration(record.value?.started_at, record.value?.finished_at));
const target = computed(() => props.graph.nodes.find(node => node.id === props.nodeId));
const output = computed(() => (target.value ? describe(target.value, props.catalog).output : undefined));
let disposed = false,
  timer: ReturnType<typeof setTimeout> | undefined;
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
async function poll(id: string) {
  const status = await workflows.status(id);
  if (disposed) return;
  const nodes = await workflows.nodes(id);
  if (disposed) return;
  if (status.data) run.value = status.data;
  if (nodes.data) record.value = nodes.data.items.find(row => row.node_id === props.nodeId) ?? null;
  if (status.data && ['queued', 'running'].includes(status.data.status)) timer = setTimeout(() => void poll(id), 1000);
  else busy.value = false;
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
    run.value = data;
    record.value = null;
    emit('started', data);
    await poll(data.id);
  } catch (error) {
    busy.value = false;
    throw error;
  }
}
onMounted(() => void prefill());
onScopeDispose(() => {
  disposed = true;
  clearTimeout(timer);
});
</script>

<template>
  <NModal
    :show="true"
    preset="card"
    :title="$t('workflow.nodeDebug')"
    style="width: min(760px, 90vw)"
    @update:show="
      value => {
        if (!value) emit('close');
      }
    "
  >
    <NAlert type="warning">{{ $t('workflow.nodeDebugWarning') }}</NAlert>
    <NButton
      class="prefill"
      :loading="filling"
      :disabled="busy || !hasAuth('workflow.node_run_latest')"
      @click="prefill"
    >
      {{ $t('workflow.nodeDebugPrefill') }}
    </NButton>
    <NAlert v-if="noHistory" type="info">{{ $t('workflow.nodeDebugNoHistory') }}</NAlert>
    <NForm :disabled="busy || filling || disabled">
      <RunInput :catalog="catalog" :value="form" @change="form = $event" @valid="inputValid = $event" />
      <section v-for="parent in parents" :key="parent.id">
        <h4>{{ describe(parent, catalog).title }} · {{ parent.id }}</h4>
        <SchemaValue
          :spec="describe(parent, catalog).output ?? {}"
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
    <NButton
      class="execute"
      type="primary"
      :loading="busy"
      :disabled="disabled || filling || !inputValid || !mocksValid || !hasAuth('workflow.update')"
      @click="start"
    >
      {{ $t('workflow.nodeDebug') }}
    </NButton>
    <NAlert v-if="run?.error && !record?.error" type="error">{{ run.error }}</NAlert>
    <template v-if="record">
      <p v-if="duration !== null">{{ $t('workflow.nodeDebugDuration') }}: {{ duration }} ms</p>
      <NButton class="result-mode" @click="resultJson = !resultJson">
        {{ $t(resultJson ? 'workflow.structured' : 'workflow.jsonMode') }}
      </NButton>
      <pre v-if="resultJson">{{ writeJson(record.output_json, true) }}</pre>
      <NodeSnapshot v-else :record="record" :output="output" />
    </template>
  </NModal>
</template>

<style scoped>
section,
.prefill,
.execute {
  margin: 12px 0;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
