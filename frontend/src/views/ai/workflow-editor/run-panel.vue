<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Detail, NodeRun, Run, Version } from '@/service/api/workflows';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { formatDateTime } from '@/utils/datetime';
import { byNode, isObject, matches, writeJson } from '@/utils/workflow/graph';
import type { Values, Schema } from '@/utils/workflow/graph';
import { describe } from './catalog';
import SchemaForm from './schema-form.vue';
import NodeSnapshot from './node-snapshot.vue';
import CodeTag from '@/components/common/code-tag.vue';
const props = defineProps<{ detail: Detail; catalog: Catalog; active: boolean }>();
const emit = defineEmits<{ snapshot: [version: string, records: Record<string, NodeRun>] }>();
const { hasAuth } = useAuth();
const list = ref<Run[]>([]),
  total = ref(0),
  page = ref(1);
const selected = ref<Run | null>(null),
  records = ref<NodeRun[]>([]),
  version = ref<Version | null>(null);
const form = ref<Values>({ input: {} }),
  busy = ref(false);
const inputSchema = computed<Schema>(
  () =>
    props.catalog.actions.find(a => a.action_id === 'workflow.run')?.input_schema?.properties?.input ?? {
      type: 'object',
      title: $t('workflow.input')
    }
);
const schema = computed<Schema>(() => ({ type: 'object', properties: { input: inputSchema.value } }));
const runInput = computed(() => form.value.input ?? {});
const validInput = computed(() => isObject(runInput.value) && matches(inputSchema.value, runInput.value));
const running = computed(() => selected.value && ['queued', 'running'].includes(selected.value.status));
let timer: ReturnType<typeof setTimeout> | undefined;
let generation = 0,
  listGeneration = 0,
  runKey = crypto.randomUUID(),
  disposed = false;
watch(
  () => writeJson(form.value),
  () => {
    runKey = crypto.randomUUID();
  }
);
async function loadList() {
  if (!hasAuth('workflow.run_list')) return;
  const current = ++listGeneration;
  const { data } = await workflows.runs(props.detail.code, page.value);
  if (current === listGeneration && data) {
    list.value = data.items;
    total.value = data.total;
  }
}
async function resolveVersion(id: string, current: number) {
  if (id === props.detail.version.id) {
    version.value = props.detail.version;
    return;
  }
  if (!hasAuth('workflow.version_list')) return;
  for (let p = 1; ; p++) {
    const { data } = await workflows.versions(props.detail.code, p);
    if (!data || current !== generation) return;
    const found = data.items.find(v => v.id === id);
    if (found) {
      version.value = found;
      return;
    }
    if (p * data.page_size >= data.total || !data.items.length) return;
  }
}
async function refresh(id: string, current: number) {
  if (current !== generation || !selected.value) return;
  if (hasAuth('workflow.run_get')) {
    const { data } = await workflows.status(id);
    if (current !== generation) return;
    if (data) selected.value = data;
  }
  if (hasAuth('workflow.node_run_list')) {
    const next: NodeRun[] = [];
    for (let p = 1; ; p++) {
      const { data } = await workflows.nodes(id, p);
      if (current !== generation) return;
      if (!data) break;
      next.push(...data.items);
      if (next.length >= data.total || !data.items.length) {
        records.value = next;
        emit('snapshot', selected.value.version_id, byNode(next));
        break;
      }
    }
  }
  if (current !== generation) return;
  if (running.value && hasAuth('workflow.run_get')) timer = setTimeout(() => void refresh(id, current), 1800);
  else await loadList();
}
function select(run: Run) {
  clearTimeout(timer);
  selected.value = run;
  version.value = null;
  records.value = [];
  emit('snapshot', run.version_id, {});
  const current = ++generation;
  void resolveVersion(run.version_id, current);
  void refresh(run.id, current);
}
async function start() {
  if (busy.value || !isObject(runInput.value) || !validInput.value) return;
  busy.value = true;
  try {
    const { data } = await workflows.run(props.detail.code, runInput.value, runKey);
    if (data && !disposed) {
      runKey = crypto.randomUUID();
      select(data);
      page.value = 1;
      await loadList();
    }
  } finally {
    busy.value = false;
  }
}
async function cancel() {
  if (busy.value || !selected.value) return;
  busy.value = true;
  const id = selected.value.id;
  try {
    const { data } = await workflows.cancel(id);
    if (data && !disposed && selected.value?.id === id) select(data);
  } finally {
    busy.value = false;
  }
}
function outputSchema(id: string) {
  const node = version.value?.graph_json.nodes.find(n => n.id === id);
  return node ? describe(node, props.catalog).output : undefined;
}
watch(
  [() => props.active, page],
  () => {
    if (props.active) void loadList();
  },
  { immediate: true }
);
onScopeDispose(() => {
  disposed = true;
  generation++;
  listGeneration++;
  clearTimeout(timer);
});
</script>

<template>
  <section class="run-panel">
    <NCard v-if="hasAuth('workflow.run')" :title="$t('workflow.run')" size="small">
      <SchemaForm
        v-if="Object.keys(inputSchema.properties ?? {}).length"
        :schema="inputSchema"
        :value="isObject(runInput) ? runInput : {}"
        @change="form = { input: $event }"
      />
      <SchemaForm v-else :schema="schema" :value="form" @change="form = $event" />
      <NButton
        type="primary"
        :loading="busy"
        :disabled="!detail.enabled || !detail.published_version_id || !validInput"
        @click="start"
      >
        {{ $t('workflow.run') }}
      </NButton>
      <small v-if="!detail.enabled || !detail.published_version_id">{{ $t('workflow.runUnavailable') }}</small>
    </NCard>
    <NCard v-if="hasAuth('workflow.run_list')" :title="$t('workflow.runs')" size="small">
      <template #header-extra>
        <NButton size="small" @click="loadList">{{ $t('workflow.refresh') }}</NButton>
      </template>
      <NEmpty v-if="!list.length" :description="$t('workflow.noRun')" />
      <NSpace v-for="item in list" :key="item.id" align="center">
        <NButton text @click="select(item)">{{ formatDateTime(item.started_at) }} · {{ item.id }}</NButton>
        <CodeTag code-set="workflow.run_status" :value="item.status" />
      </NSpace>
      <NPagination v-if="total > 20" v-model:page="page" :page-size="20" :item-count="total" />
    </NCard>
    <NCard v-if="selected" :title="selected.id" size="small">
      <NSpace>
        <CodeTag code-set="workflow.run_status" :value="selected.status" />
        <NButton v-if="running && hasAuth('workflow.run_cancel')" :loading="busy" @click="cancel">
          {{ $t('workflow.cancel') }}
        </NButton>
      </NSpace>
      <NAlert v-if="selected.error" type="error" :title="$t('workflow.error')">{{ selected.error }}</NAlert>
      <template v-if="selected.status === 'succeeded' && version?.graph_json.nodes.some(n => n.type === 'end')">
        <h3>{{ $t('workflow.runOutput') }}</h3>
        <pre>{{ writeJson(selected.output_json, true) }}</pre>
      </template>
      <h3>{{ $t('workflow.nodes') }}</h3>
      <NCollapse>
        <NCollapseItem v-for="record in records" :key="record.id" :name="record.node_id" :title="record.node_id">
          <template #header-extra><CodeTag code-set="workflow.run_status" :value="record.status" /></template>
          <NodeSnapshot :record="record" :output="outputSchema(record.node_id)" />
        </NCollapseItem>
      </NCollapse>
    </NCard>
  </section>
</template>

<style scoped>
.run-panel {
  display: grid;
  gap: 16px;
  max-width: 1080px;
  margin: 0 auto;
  padding: 16px;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
h3 {
  margin: 16px 0 8px;
  font-weight: 600;
}
</style>
