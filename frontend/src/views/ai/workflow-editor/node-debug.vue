<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Run } from '@/service/api/workflows';
import type { Graph, Values } from '@/utils/workflow/graph';
import { isObject, readJson, writeJson } from '@/utils/workflow/graph';
import { debugParents, debugPrefill } from '@/utils/workflow/node-debug';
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
</style>
