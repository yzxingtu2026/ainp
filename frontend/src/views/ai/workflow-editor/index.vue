<script setup lang="ts">
import { computed, h, ref, watch, onScopeDispose, onMounted, nextTick, shallowRef, triggerRef } from 'vue';
import { useRoute, useRouter, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { Icon } from '@iconify/vue';
import { addEdge, Background, Controls, MiniMap, VueFlow } from '@xyflow/vue';
import type { Connection, Edge, VueFlowInstance } from '@xyflow/vue';
import type { TreeOption } from 'naive-ui';
import '@xyflow/vue/style.css';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Connector, Detail, NodeRun, Run } from '@/service/api/workflows';
import { fromCanvas, history, toCanvas, readJson, writeJson, isObject, validConnection } from '@/utils/workflow/graph';
import type { CanvasNode, Graph, Values } from '@/utils/workflow/graph';
import { useAuth } from '@/hooks/business/auth';
import { useAuthStore } from '@/store/modules/auth';
import { $t } from '@/locales';
import {
  bindingIssue,
  describe,
  endDraftIssue,
  paletteActions,
  projectCapability,
  upstream,
  validDraft
} from './catalog';
import { bindingLabel, cardFields } from './card-fields';
import { nodeTitle } from './node-title';
import { bindPlan, edgeDependents, pickerTree, unbindPlan } from './binding';
import type { BindTarget } from './binding';
import { copyPlainText } from '@/components/ai/clipboard';
import { getAdminApplication } from '@/composition/runtime';
import { workflowRenderers } from './node-renderers';
import WorkflowNode from './workflow-node.vue';
import NodeCardFields from './node-card-fields.vue';
import OutputSchemaTree from './output-schema-tree.vue';
import { categoryIcon, fallbackGroupIcon, nodeIcon } from './node-icons';
import { expandedGroups, toggleGroup } from './palette-state';
import SchemaForm from './schema-form.vue';
import RunPanel from './run-panel.vue';
import RunInput from './run-input.vue';
import NodeDebug from './node-debug.vue';
import NodeInspector from './node-inspector.vue';
import { draftTopologyValid, sameRunGraph } from '@/utils/workflow/draft-run';
import { debugDuration } from '@/utils/workflow/node-debug';
import {
  activeEdgeIds,
  followAfterMove,
  followCenter,
  motionDuration,
  nodeMotion,
  runActive,
  runProgress,
  skippedNodeIds
} from '@/utils/workflow/run-motion';
import NodeSnapshot from './node-snapshot.vue';
import WorkflowEdge from './workflow-edge.vue';

const route = useRoute(),
  router = useRouter(),
  auth = useAuthStore(),
  { hasAuth } = useAuth();
const renderers = workflowRenderers(getAdminApplication().workflowNodes);
const code = computed(() => String(route.params.code || ''));
const detail = ref<Detail | null>(null),
  catalog = ref<Catalog>({ node_types: [], actions: [] }),
  loading = ref(false);
const connectorRows = ref<Connector[]>([]);
const connectorPage = ref(1);
const connectorTotal = ref(0);
let generation = 0;
let listRequest = 0;
async function listConnectors(page: number) {
  const current = generation;
  const request = ++listRequest;
  const { data } = await workflows.connectors(page);
  if (current !== generation || request !== listRequest || !data) return;
  connectorPage.value = page;
  connectorTotal.value = data.total;
  connectorRows.value = data.items.filter(c => c.enabled);
}
async function preview(connectorCode: string) {
  const current = generation;
  const { data } = await workflows.preview(connectorCode);
  if (current === generation && data) {
    catalog.value.previews = { ...catalog.value.previews, [connectorCode]: data.capabilities };
  }
}
const sandbox = shallowRef<Graph['sandbox']>();
const nodes = shallowRef<CanvasNode[]>([]),
  edges = shallowRef<Edge[]>([]),
  flow = shallowRef<VueFlowInstance<CanvasNode, Edge>>();
const tab = ref('canvas'),
  selectedId = ref(''),
  search = ref(''),
  saved = ref(''),
  saveFailed = ref(false),
  saving = ref(false),
  publishing = ref(false);
const timeline = shallowRef(history('')),
  records = shallowRef<Record<string, NodeRun>>({});
const activeRun = shallowRef<Run | null>(null);
const historyRun = shallowRef<Run | null>(null);
const graph = computed(() => fromCanvas(nodes.value, edges.value, sandbox.value)),
  raw = computed(() => writeJson(graph.value));
const dirty = computed(() => Boolean(detail.value) && raw.value !== saved.value);
const editable = computed(() => hasAuth('workflow.update') && catalog.value.node_types.length > 0 && !publishing.value);
const endIssue = computed(() => endDraftIssue(graph.value));
const valid = computed(() => validDraft(graph.value, catalog.value));
const nodeDebugOpen = ref(false);
const debugNodeId = ref('');
const inspectedId = ref('');
function openNodeDebug(id: string) {
  debugNodeId.value = id;
  nodeDebugOpen.value = true;
}
function inspect(id: string) {
  inspectedId.value = id;
  selectedId.value = '';
}
async function prepareNodeDebug() {
  const current = generation;
  if (!editable.value || !(await persist()) || current !== generation || dirty.value) return false;
  return detail.value?.revision ?? false;
}
const debugOpen = ref(false),
  debugBusy = ref(false),
  debugInput = ref<Values>({ input: {} }),
  debugInputValid = ref(true);
const debugRun = ref<Run | null>(null);
function nodeDebugStarted(run: Run) {
  historyRun.value = null;
  debugRun.value = run;
  if (detail.value && run.graph_snapshot && sameRunGraph(run.graph_snapshot, graph.value))
    detail.value.version.id = run.version_id;
}
let debugKey = crypto.randomUUID();
const debugInvalid = computed(() => !valid.value || !draftTopologyValid(graph.value));
const debugUnavailable = computed(
  () => debugInvalid.value || (!dirty.value && detail.value?.version.status !== 'draft')
);
async function startDraft() {
  if (
    !editable.value ||
    debugBusy.value ||
    debugUnavailable.value ||
    !debugInputValid.value ||
    !isObject(debugInput.value.input)
  )
    return;
  const current = generation;
  debugBusy.value = true;
  try {
    if (!(await persist()) || current !== generation || dirty.value || !detail.value) return;
    const { data } = await workflows.draftRun(code.value, detail.value.revision, debugInput.value.input, debugKey);
    if (data && current === generation) {
      debugKey = crypto.randomUUID();
      historyRun.value = null;
      debugRun.value = data;
      // update returns only a revision when the first post-publish edit creates a draft.
      detail.value.version.id = data.version_id;
      debugOpen.value = false;
    }
  } finally {
    if (current === generation) debugBusy.value = false;
  }
}
watch(
  () => writeJson(debugInput.value),
  () => {
    debugKey = crypto.randomUUID();
  }
);

const selected = computed(() => graph.value.nodes.find(n => n.id === selectedId.value));
const spec = computed(() => selected.value && describe(selected.value, catalog.value));
const configSchema = computed(() => {
  const schema = spec.value?.type?.config_schema ?? {};
  if (!spec.value?.input?.properties) return schema;
  return {
    ...schema,
    properties: Object.fromEntries(
      Object.entries(schema.properties ?? {}).filter(
        ([k]) =>
          k !== 'arguments' &&
          k !== 'mapping' &&
          !(spec.value?.capability && ['connector_code', 'capability', 'fingerprint'].includes(k))
      )
    )
  };
});
const refs = computed(() => upstream(graph.value, selectedId.value, catalog.value));
const labels = computed(() => new Map(graph.value.nodes.map(n => [n.id, nodeTitle(n, catalog.value)])));
const inspected = computed(() => graph.value.nodes.find(n => n.id === inspectedId.value));
const cards = computed(() => new Map(graph.value.nodes.map(n => [n.id, cardFields(n, catalog.value, graph.value)])));
function wideCard(id: string, kind: string) {
  if (renderers.card(kind)) return false;
  const card = cards.value.get(id);
  return Boolean(card?.inputs.length || card?.outputs.length);
}
function locateField(id: string, key: string) {
  selectedId.value = id;
  inspectedId.value = '';
  if (!key) return;
  let attempts = 12;
  const focus = () => {
    const target = document.querySelector(`.n-drawer [data-field-key=${CSS.escape(key)}]`);
    if (target) {
      target.scrollIntoView({ block: 'center', behavior: 'smooth' });
      target.classList.add('field-anchor');
      setTimeout(() => target.classList.remove('field-anchor'), 1700);
    } else if (attempts-- > 0) {
      setTimeout(focus, 90);
    }
  };
  void nextTick(() => setTimeout(focus, 60));
}
async function copyPath(path: string) {
  if (await copyPlainText(path)) window.$message?.success($t('workflow.pathCopied'));
  else window.$message?.warning($t('workflow.copyFailed'));
}
interface PaletteEntry {
  id: string;
  kind: string;
  title: string;
  hint?: string;
  config?: Values;
}
interface PaletteGroup {
  key: string;
  title: string;
  icon: string;
  rank: number;
  entries: PaletteEntry[];
}
function categoryRank(category: string) {
  if (category === 'trigger') return 0;
  if (category === 'control') return 1;
  if (category === 'action') return 2;
  return 3;
}
const palette = computed<PaletteGroup[]>(() => {
  const needle = search.value.trim().toLowerCase();
  const meta = new Map((catalog.value.groups ?? []).map(group => [group.kind + ':' + group.id, group]));
  const groups = new Map<string, PaletteGroup>();
  const collect = (kind: 'category' | 'capability' | 'connector', id: string, entry: PaletteEntry) => {
    const key = kind + ':' + id;
    const info = meta.get(key);
    const title = kind === 'connector' ? $t('workflow.connectors') : (info?.title ?? id);
    if (!(entry.title + ' ' + entry.id + ' ' + title + ' ' + id).toLowerCase().includes(needle)) return;
    if (!groups.has(key)) {
      const icon =
        kind === 'category'
          ? categoryIcon(id)
          : kind === 'capability'
            ? (info?.icon ?? fallbackGroupIcon)
            : 'mdi:connection';
      groups.set(key, { key, title, icon, rank: kind === 'category' ? categoryRank(id) : 3, entries: [] });
    }
    groups.get(key)!.entries.push(entry);
  };
  for (const n of catalog.value.node_types) {
    if (n.id === 'action' || n.id === 'connector.call') continue;
    collect('category', n.category, { id: n.id, kind: n.id, title: n.title });
  }
  for (const [connectorCode, caps] of Object.entries(catalog.value.previews ?? {})) {
    for (const cap of caps) {
      collect('connector', '', {
        id: JSON.stringify([connectorCode, cap.name]),
        kind: 'connector.call',
        title: connectorCode + ' · ' + cap.name,
        config: projectCapability(connectorCode, cap),
        hint: [cap.description, cap.risk, ...Object.values(cap.input_schema.properties ?? {}).map(field => field.title)]
          .filter(Boolean)
          .join(' · ')
      });
    }
  }
  for (const a of paletteActions(catalog.value)) {
    collect('capability', a.capability, { id: a.action_id, kind: 'action', title: a.name });
  }
  return [...groups.values()].sort(
    (a, b) => a.rank - b.rank || a.title.localeCompare(b.title) || a.key.localeCompare(b.key)
  );
});
const searching = computed(() => Boolean(search.value.trim()));
function expanded(key: string) {
  return searching.value || expandedGroups.value.has(key);
}
function entryIcon(group: PaletteGroup, item: PaletteEntry) {
  return item.kind === 'action' ? group.icon : nodeIcon(item.kind);
}
function segments(title: string) {
  const needle = search.value.trim().toLowerCase();
  if (!needle) return [{ text: title, hit: false }];
  const parts: { text: string; hit: boolean }[] = [];
  let rest = title;
  let index = rest.toLowerCase().indexOf(needle);
  while (index >= 0) {
    if (index > 0) parts.push({ text: rest.slice(0, index), hit: false });
    parts.push({ text: rest.slice(index, index + needle.length), hit: true });
    rest = rest.slice(index + needle.length);
    index = rest.toLowerCase().indexOf(needle);
  }
  if (rest) parts.push({ text: rest, hit: false });
  return parts;
}
let timer: ReturnType<typeof setTimeout> | undefined,
  dragging = false,
  restoring = false;
let inFlight: Promise<boolean> | undefined;
function restore(text: string) {
  restoring = true;
  const model = toCanvas(readJson(text) as Graph);
  sandbox.value = model.sandbox;
  nodes.value = model.nodes;
  edges.value = model.edges;
  void nextTick(() => {
    restoring = false;
  });
}
function remember() {
  timeline.value.record(raw.value);
  triggerRef(timeline);
}
function travel(direction: 'undo' | 'redo') {
  restore(timeline.value[direction]());
  triggerRef(timeline);
}
watch(
  raw,
  () => {
    if (detail.value && !dragging) remember();
  },
  { flush: 'post' }
);
function updateConfig(config: Values) {
  if (!editable.value) return;
  nodes.value = nodes.value.map(n => (n.id === selectedId.value ? { ...n, data: { ...n.data, config } } : n));
}
const canvasEl = ref<HTMLElement>();
const followRun = ref(true);
const now = ref(Date.now());
let clock: ReturnType<typeof setInterval> | undefined;
let failureNotified = '';
const runLive = computed(() => runActive(activeRun.value));
const skipped = computed(() =>
  skippedNodeIds(graph.value.nodes.map(node => node.id), records.value, activeRun.value)
);
const activeEdges = computed(() => activeEdgeIds(edges.value, records.value, activeRun.value));
const progress = computed(() => runProgress(records.value, graph.value.nodes.length));
const elapsed = computed(() => {
  const run = activeRun.value;
  if (!run) return '';
  return motionDuration(debugDuration(run.started_at, run.finished_at ?? new Date(now.value).toISOString()));
});
function nodeDuration(record?: NodeRun) {
  return record ? debugDuration(record.started_at, record.finished_at) : null;
}
function openRunHistory(run?: Run | null) {
  if (run) historyRun.value = run;
  tab.value = 'runs';
}
function followMoveStart(move: { event: unknown }) {
  followRun.value = followAfterMove(followRun.value, move.event);
}
watch(
  runLive,
  live => {
    clearInterval(clock);
    if (live) {
      now.value = Date.now();
      clock = setInterval(() => {
        now.value = Date.now();
      }, 1000);
    }
  },
  { immediate: true }
);
watch(activeRun, (run, previous) => {
  if (run && runActive(run) && run.id !== previous?.id) followRun.value = true;
  if (run?.status === 'failed' && failureNotified !== run.id) {
    failureNotified = run.id;
    const failedRun = run;
    window.$message?.error('', {
      render: () =>
        h('span', { class: 'run-failure-link', onClick: () => openRunHistory(failedRun) }, $t('workflow.runFailedToast'))
    });
  }
});
watch([records, followRun, runLive, nodes], () => {
  const instance = flow.value;
  const canvas = canvasEl.value;
  if (!instance || !canvas || !followRun.value || !runLive.value) return;
  const center = followCenter({
    follow: followRun.value,
    run: activeRun.value,
    records: records.value,
    nodes: nodes.value,
    viewport: instance.viewport.value,
    size: { width: canvas.clientWidth, height: canvas.clientHeight }
  });
  if (center) void instance.setCenter(center.x, center.y, { duration: 300, zoom: instance.viewport.value.zoom });
});
const bindPicker = shallowRef<{ nodeId: string; key: string; x: number; y: number } | null>(null);
const pickerSession = ref(0);
const bindDrag = shallowRef<{
  path: string;
  from: { x: number; y: number };
  to: { x: number; y: number };
  target: { nodeId: string; key: string; valid: boolean; reason?: string } | null;
} | null>(null);
const pickerOptions = computed<TreeOption[]>(() =>
  bindPicker.value ? (pickerTree(graph.value, catalog.value, bindPicker.value.nodeId) as TreeOption[]) : []
);
const pickerExpanded = computed(() => pickerOptions.value.map(option => String(option.key)));
const drawerBindings = computed(() => {
  const node = selected.value;
  if (!node || !isObject(node.config.mapping)) return {};
  return Object.fromEntries(
    Object.entries(node.config.mapping).map(([key, path]) => [
      key,
      {
        label: typeof path === 'string' ? bindingLabel(graph.value, catalog.value, path) : String(path),
        issue: bindingIssue(graph.value, catalog.value, node.id, path)
      }
    ])
  );
});
const bindPreviewPath = computed(() => {
  const state = bindDrag.value;
  if (!state) return '';
  const mid = (state.from.x + state.to.x) / 2;
  return `M ${state.from.x} ${state.from.y} C ${mid} ${state.from.y}, ${mid} ${state.to.y}, ${state.to.x} ${state.to.y}`;
});
function setNodeConfig(id: string, config: Values) {
  nodes.value = nodes.value.map(n => (n.id === id ? { ...n, data: { ...n.data, config } } : n));
}
function applyBinding(path: string, target: BindTarget) {
  if (!editable.value) return;
  const plan = bindPlan(graph.value, path, target);
  if (!plan.ok) {
    window.$message?.warning($t(plan.reason));
    return;
  }
  const node = graph.value.nodes.find(n => n.id === target.nodeId);
  if (!node) return;
  setNodeConfig(target.nodeId, { ...node.config, mapping: plan.mapping });
  if (plan.edge)
    edges.value = addEdge(
      {
        source: plan.edge.source,
        target: plan.edge.target,
        sourceHandle: plan.edge.source_handle ?? null,
        targetHandle: 'input'
      },
      edges.value
    );
  window.$message?.success($t('workflow.bindSuccess'));
}
function unbind(nodeId: string, key: string) {
  if (!editable.value) return;
  const node = graph.value.nodes.find(n => n.id === nodeId);
  if (!node || !isObject(node.config.mapping)) return;
  setNodeConfig(nodeId, { ...node.config, mapping: unbindPlan(node.config.mapping, key) });
  window.$message?.success($t('workflow.unbindSuccess'));
}
function openBindingPicker(nodeId: string, key: string, event: MouseEvent) {
  if (!editable.value) return;
  pickerSession.value++;
  bindPicker.value = { nodeId, key, x: event.clientX, y: event.clientY };
}
function pickBinding(keys: Array<string | number | undefined>) {
  const picker = bindPicker.value;
  const path = keys.find(key => typeof key === 'string');
  if (!picker || !path) return;
  bindPicker.value = null;
  applyBinding(path, { nodeId: picker.nodeId, key: picker.key });
}
function canvasPoint(event: { clientX: number; clientY: number }) {
  const rect = canvasEl.value?.getBoundingClientRect();
  return { x: event.clientX - (rect?.left ?? 0), y: event.clientY - (rect?.top ?? 0) };
}
function bindingDragMove(event: PointerEvent) {
  const state = bindDrag.value;
  if (!state) return;
  const hit = document
    .elementFromPoint(event.clientX, event.clientY)
    ?.closest<HTMLElement>('[data-bind-node][data-bind-key]');
  let target: { nodeId: string; key: string; valid: boolean; reason?: string } | null = null;
  if (hit?.dataset.bindNode && hit.dataset.bindKey !== undefined) {
    const candidate = { nodeId: hit.dataset.bindNode, key: hit.dataset.bindKey };
    const plan = bindPlan(graph.value, state.path, candidate);
    target = { ...candidate, valid: plan.ok, reason: plan.ok ? undefined : plan.reason };
  }
  bindDrag.value = { ...state, to: canvasPoint(event), target };
}
function bindingDragEnd() {
  const state = bindDrag.value;
  window.removeEventListener('pointermove', bindingDragMove);
  window.removeEventListener('pointerup', bindingDragEnd);
  bindDrag.value = null;
  if (!state?.target) return;
  applyBinding(state.path, { nodeId: state.target.nodeId, key: state.target.key });
}
function startBindingDrag(path: string, event: PointerEvent) {
  if (!editable.value) return;
  const rect = (event.currentTarget as HTMLElement | null)?.getBoundingClientRect();
  const from = rect ? canvasPoint({ clientX: rect.right, clientY: rect.top + rect.height / 2 }) : canvasPoint(event);
  bindDrag.value = { path, from, to: canvasPoint(event), target: null };
  window.addEventListener('pointermove', bindingDragMove);
  window.addEventListener('pointerup', bindingDragEnd);
}
function add(kind: string, id: string, point?: { x: number; y: number }) {
  if (!editable.value) return;
  if (kind === 'end' && nodes.value.some(n => n.data.kind === 'end')) {
    window.$message?.warning($t('workflow.endDuplicate'));
    return;
  }
  const options = palette.value.flatMap(group => group.entries);
  const entry = options.find(item => item.kind === kind && item.id === id);
  if (!entry) return;
  const node: CanvasNode = {
    id: 'n-' + crypto.randomUUID(),
    type: 'workflow',
    position: point ?? { x: 32 + nodes.value.length * 32, y: 64 },
    data: { kind, config: entry.config ? { ...entry.config } : kind === 'action' ? { action_id: id } : {} }
  };
  if (kind === 'script') {
    node.data.config = { language: 'node', source: '' };
    sandbox.value = { nodes: [...(sandbox.value?.nodes ?? []), node.id], actions: sandbox.value?.actions ?? [] };
  }
  nodes.value = [...nodes.value, node];
  selectedId.value = node.id;
  inspectedId.value = '';
}
function drag(event: DragEvent, id: string, kind: string) {
  event.dataTransfer?.setData('application/workflow-node', JSON.stringify([kind, id]));
}
function drop(event: DragEvent) {
  const data = event.dataTransfer?.getData('application/workflow-node');
  if (!data || !flow.value) return;
  try {
    const [kind, id] = JSON.parse(data);
    add(kind, id, flow.value.screenToFlowPosition({ x: event.clientX, y: event.clientY }));
  } catch {
    return;
  }
}
function validEdge(edge: Connection | Edge) {
  return validConnection(
    graph.value.nodes,
    graph.value.edges,
    { source: edge.source, target: edge.target, source_handle: edge.sourceHandle ?? undefined },
    edge.targetHandle,
    'id' in edge
  );
}
function invalidEdge() {
  window.$message?.warning($t('workflow.invalidEdge'));
}
function startDrag() {
  dragging = true;
}
function stopDrag() {
  dragging = false;
  remember();
  schedule();
}
function connect(edge: Connection) {
  if (editable.value && validEdge(edge)) edges.value = addEdge(edge, edges.value);
}
watch(edges, (next, previous) => {
  if (restoring || !detail.value || !previous) return;
  const removed = previous.filter(
    edge =>
      !next.some(
        item =>
          item.source === edge.source &&
          item.target === edge.target &&
          (item.sourceHandle ?? '') === (edge.sourceHandle ?? '')
      )
  );
  const broken = removed.flatMap(edge => edgeDependents(graph.value, { source: edge.source, target: edge.target }));
  if (broken.length) window.$message?.warning($t('workflow.bindingEdgeRemoved', { count: broken.length }));
});
async function load() {
  const current = ++generation;
  clearTimeout(timer);
  inFlight = undefined;
  saving.value = false;
  publishing.value = false;
  loading.value = true;
  debugOpen.value = false;
  debugBusy.value = false;
  debugRun.value = null;
  nodeDebugOpen.value = false;
  debugNodeId.value = '';
  inspectedId.value = '';
  activeRun.value = null;
  historyRun.value = null;
  saveFailed.value = false;
  selectedId.value = '';
  records.value = {};
  detail.value = null;
  connectorRows.value = [];
  connectorTotal.value = 0;
  connectorPage.value = 1;
  sandbox.value = undefined;
  nodes.value = [];
  edges.value = [];
  catalog.value = { node_types: [], actions: [] };
  tab.value = route.query.tab === 'runs' ? 'runs' : 'canvas';
  const [result, types] = await Promise.all([
    workflows.get(code.value),
    hasAuth('workflow.node_catalog') ? workflows.catalog() : null
  ]);
  if (current !== generation) return;
  loading.value = false;
  if (!result.data || result.data.version.graph_json.schema_version !== 1) return;
  catalog.value = types?.data ?? catalog.value;
  restore(writeJson(result.data.version.graph_json));
  saved.value = raw.value;
  timeline.value = history(raw.value);
  detail.value = result.data;
  if (
    hasAuth('workflow.connector_list') &&
    hasAuth('workflow.capability_preview') &&
    catalog.value.node_types.some(n => n.id === 'connector.call')
  ) {
    void listConnectors(1);
    const codes = new Set(
      graph.value.nodes.filter(n => n.type === 'connector.call').map(n => String(n.config.connector_code))
    );
    for (const key of codes) void preview(key);
  }
}
async function persist() {
  if (inFlight) return inFlight;
  if (!dirty.value) return true;
  if (!detail.value || !editable.value || !valid.value) return false;
  const current = generation,
    model = graph.value,
    snapshot = raw.value;
  saving.value = true;
  saveFailed.value = false;
  inFlight = workflows
    .update(code.value, detail.value.revision, { graph_json: model })
    .then(({ data }) => {
      if (current !== generation || !detail.value) return false;
      if (!data) {
        saveFailed.value = true;
        return false;
      }
      detail.value.revision = data.revision;
      // The first edit after publication creates a new draft. update returns only its revision.
      if (detail.value.version.status === 'published') {
        detail.value.version.id = '';
        records.value = {};
      }
      detail.value.version.status = 'draft';
      detail.value.version.graph_json = model;
      saved.value = snapshot;
      return true;
    })
    .finally(() => {
      if (current === generation) {
        saving.value = false;
        inFlight = undefined;
        if (dirty.value && !saveFailed.value) schedule();
      }
    });
  return inFlight;
}
function schedule() {
  clearTimeout(timer);
  if (dirty.value && editable.value && valid.value && !dragging) timer = setTimeout(() => void persist(), 650);
}
watch(raw, () => {
  debugKey = crypto.randomUUID();
  records.value = {};
  saveFailed.value = false;
  schedule();
});
async function publish() {
  if (!detail.value || !hasAuth('workflow.publish') || endIssue.value || publishing.value) return;
  const current = generation;
  if (!(await persist()) || current !== generation || dirty.value || publishing.value) return;
  publishing.value = true;
  try {
    const { data } = await workflows.publish(code.value, detail.value.revision);
    if (data && current === generation) await load();
  } finally {
    if (current === generation) publishing.value = false;
  }
}
const unpublished = computed(() => dirty.value || detail.value?.version.status === 'draft');
function guard() {
  return !unpublished.value || window.confirm($t('workflow.leave'));
}
onBeforeRouteLeave(guard);
onBeforeRouteUpdate((to, from) => to.params.code === from.params.code || guard());
function unload(event: BeforeUnloadEvent) {
  if (unpublished.value) {
    event.preventDefault();
    event.returnValue = '';
  }
}
function applyRunSnapshot(version: string, rows: Record<string, NodeRun>, snapshot?: Graph, run?: Run) {
  const canvas = snapshot && toCanvas(snapshot);
  const sameGraph = !canvas || sameRunGraph(fromCanvas(canvas.nodes, canvas.edges, snapshot?.sandbox), graph.value);
  records.value = version === detail.value?.version.id && !dirty.value && sameGraph ? rows : {};
  const current = activeRun.value;
  if (!run) activeRun.value = null;
  else if (
    !current ||
    current.id !== run.id ||
    current.status !== run.status ||
    current.finished_at !== run.finished_at
  )
    activeRun.value = run;
}
onMounted(() => window.addEventListener('beforeunload', unload));
onScopeDispose(() => {
  generation++;
  clearTimeout(timer);
  clearInterval(clock);
  window.removeEventListener('beforeunload', unload);
  window.removeEventListener('pointermove', bindingDragMove);
  window.removeEventListener('pointerup', bindingDragEnd);
});
watch([code, () => auth.userInfo.tenantId, () => auth.userInfo.userId], load, { immediate: true });
</script>

<template>
  <div class="editor">
    <header>
      <NButton text @click="router.push('/ai/workflows')">← {{ $t('common.back') }}</NButton>
      <h2>{{ detail?.name }}</h2>
      <small>{{ code }}</small>
      <template v-if="detail">
        <NTag size="small">
          {{
            saving
              ? $t('workflow.saving')
              : dirty
                ? $t('workflow.unsaved')
                : detail.version.status === 'draft'
                  ? $t('workflow.draft')
                  : $t('workflow.published')
          }}
        </NTag>
        <div v-if="activeRun" class="run-glance">
          <template v-if="runLive">
            <span class="glance-track">
              <i :style="{ width: progress.percent + '%' }" />
            </span>
            <span>{{ $t('workflow.runningProgress', { done: progress.done, total: progress.total }) }}</span>
            <span class="glance-time">{{ elapsed }}</span>
          </template>
          <button
            v-else
            type="button"
            class="glance-pill"
            :class="activeRun.status"
            data-testid="run-glance-pill"
            @click="openRunHistory(activeRun)"
          >
            <Icon
              :icon="
                activeRun.status === 'succeeded'
                  ? 'mdi:check-circle'
                  : activeRun.status === 'failed'
                    ? 'mdi:close-circle'
                    : 'mdi:minus-circle'
              "
            />
            {{
              $t(
                activeRun.status === 'succeeded'
                  ? 'workflow.statusSucceeded'
                  : activeRun.status === 'failed'
                    ? 'workflow.statusFailed'
                    : 'workflow.statusCancelled'
              )
            }}
            <span class="glance-time">{{ elapsed }}</span>
          </button>
        </div>
        <NSpace class="ml-auto">
          <NTooltip v-if="editable" trigger="hover">
            <template #trigger>
              <span>
                <NButton
                  data-testid="draft-run"
                  :disabled="debugUnavailable"
                  :loading="debugBusy"
                  @click="debugOpen = true"
                >
                  {{ $t('workflow.draftRun') }}
                </NButton>
              </span>
            </template>
            {{
              $t(
                debugInvalid
                  ? (endIssue ?? 'workflow.invalid')
                  : debugUnavailable
                    ? 'workflow.draftRunUnavailable'
                    : 'workflow.draftRunWarning'
              )
            }}
          </NTooltip>
          <NButton v-if="editable" :disabled="!dirty || !valid" :loading="saving" @click="persist">
            {{ $t('workflow.save') }}
          </NButton>
          <NButton
            v-if="hasAuth('workflow.publish')"
            type="primary"
            :loading="publishing"
            :disabled="saving || Boolean(endIssue) || (dirty && !valid) || !unpublished"
            @click="publish"
          >
            {{ $t('workflow.publish') }}
          </NButton>
        </NSpace>
      </template>
    </header>
    <NSpin v-if="loading" />
    <NEmpty v-else-if="!detail" :description="$t('workflow.unknownGraph')" />
    <template v-else>
      <NAlert v-if="saveFailed" type="error">
        {{ $t('workflow.saveFailed') }}
        <NButton @click="guard() && load()">{{ $t('workflow.reload') }}</NButton>
      </NAlert>
      <NAlert v-else-if="endIssue || (dirty && !valid)" type="warning">{{ $t(endIssue ?? 'workflow.invalid') }}</NAlert>
      <NSpace v-if="debugRun && tab === 'canvas'" align="center">
        <NTag type="warning">
          {{ $t(debugRun.trigger_source === 'node_debug' ? 'workflow.nodeDebug' : 'workflow.draftRunBadge') }}
        </NTag>
        <NButton @click="tab = 'runs'">{{ $t('workflow.runs') }}</NButton>
      </NSpace>
      <NModal v-model:show="debugOpen" preset="card" :title="$t('workflow.draftRun')" style="width: min(640px, 90vw)">
        <NAlert type="warning">{{ $t('workflow.draftRunWarning') }}</NAlert>
        <RunInput
          :catalog="catalog"
          :value="debugInput"
          @change="debugInput = $event"
          @valid="debugInputValid = $event"
        />
        <template #footer>
          <NSpace justify="end">
            <NButton :disabled="debugBusy" @click="debugOpen = false">{{ $t('common.cancel') }}</NButton>
            <NButton
              data-testid="confirm-draft-run"
              type="warning"
              :disabled="debugUnavailable || !debugInputValid"
              :loading="debugBusy"
              @click="startDraft"
            >
              {{ $t('workflow.draftRunConfirm') }}
            </NButton>
          </NSpace>
        </template>
      </NModal>
      <NTabs v-model:value="tab" type="line">
        <NTabPane name="canvas" :tab="$t('workflow.canvas')" display-directive="show">
          <div class="workspace">
            <aside v-if="editable" class="palette">
              <div class="palette-search">
                <NInput v-model:value="search" clearable :placeholder="$t('workflow.search')" />
              </div>
              <section v-if="connectorRows.length || connectorTotal" class="palette-connectors">
                <h4>{{ $t('workflow.previewConnector') }}</h4>
                <NButton v-for="item in connectorRows" :key="item.code" size="small" @click="preview(item.code)">
                  {{ item.name }}
                </NButton>
                <NPagination
                  v-if="connectorTotal > 20"
                  simple
                  :page="connectorPage"
                  :page-size="20"
                  :item-count="connectorTotal"
                  @update:page="listConnectors"
                />
              </section>
              <NEmpty
                v-if="searching && !palette.length"
                size="small"
                class="palette-empty"
                :description="$t('workflow.searchEmpty')"
              />
              <section
                v-for="group in palette"
                :key="group.key"
                class="palette-group"
                :class="{ open: expanded(group.key) }"
              >
                <button
                  type="button"
                  class="group-header"
                  :aria-expanded="expanded(group.key)"
                  @click="!searching && toggleGroup(group.key)"
                >
                  <Icon :icon="group.icon" class="group-icon" />
                  <span class="group-title">{{ group.title }}</span>
                  <span class="group-count">{{ group.entries.length }}</span>
                  <Icon icon="mdi:chevron-down" class="group-arrow" />
                </button>
                <div class="group-body">
                  <div class="group-body-inner">
                    <NTooltip v-for="item in group.entries" :key="item.kind + item.id" trigger="hover">
                      <template #trigger>
                        <NButton
                          block
                          quaternary
                          size="small"
                          draggable="true"
                          class="palette-entry"
                          :data-entry-id="item.id"
                          @dragstart="drag($event, item.id, item.kind)"
                          @click="add(item.kind, item.id)"
                        >
                          <span class="entry-label">
                            <Icon :icon="entryIcon(group, item)" class="entry-icon" />
                            <span class="entry-title">
                              <template v-for="(part, index) in segments(item.title)" :key="index">
                                <mark v-if="part.hit">{{ part.text }}</mark>
                                <template v-else>{{ part.text }}</template>
                              </template>
                            </span>
                            <Icon icon="mdi:drag-vertical" class="entry-grip" />
                          </span>
                        </NButton>
                      </template>
                      {{ item.hint ?? item.id }}
                    </NTooltip>
                  </div>
                </div>
              </section>
            </aside>
            <main ref="canvasEl" class="canvas" @dragover.prevent @drop.prevent="drop">
              <VueFlow
                v-model:nodes="nodes"
                v-model:edges="edges"
                fit-view
                snap-to-grid
                :snap-grid="[16, 16]"
                :default-edge-options="{ type: 'workflow' }"
                selection-on-drag
                :pan-on-drag="[1, 2]"
                :nodes-draggable="editable"
                :nodes-connectable="editable"
                :delete-key-code="editable ? ['Delete', 'Backspace'] : null"
                :edges-reconnectable="false"
                :is-valid-connection="validEdge"
                @init="flow = $event"
                @connect="connect"
                @connect-end="
                  e => {
                    if (e.connectionState.isValid === false) invalidEdge();
                  }
                "
                @node-click="
                  e => {
                    selectedId = e.node.id;
                    inspectedId = '';
                  }
                "
                @node-drag-start="startDrag"
                @node-drag-stop="stopDrag"
                @move-start="followMoveStart"
              >
                <template #node-workflow="{ id, data, selected: active }">
                  <WorkflowNode
                    :kind="data.kind"
                    :selected="active"
                    :title="labels.get(id) ?? data.kind"
                    :editable="editable"
                    :summary="String(data.config.action_id ?? data.config.condition ?? id)"
                    :motion="nodeMotion(records[id], skipped.has(id))"
                    :duration="nodeDuration(records[id])"
                    :wide="wideCard(id, data.kind)"
                    :data-bind-node="id"
                    :data-bind-key="['action', 'connector.call'].includes(data.kind) ? undefined : ''"
                    @inspect="inspect(id)"
                  >
                    <template v-if="renderers.card(data.kind)" #default>
                      <component
                        :is="renderers.card(data.kind)"
                        :config="data.config"
                        :title="labels.get(id) ?? data.kind"
                      />
                    </template>
                    <template v-else #fields>
                      <NodeCardFields
                        :node-id="id"
                        :inputs="cards.get(id)?.inputs ?? []"
                        :outputs="cards.get(id)?.outputs ?? []"
                        :editable="editable"
                        :drag-active="Boolean(bindDrag)"
                        :drop-target="bindDrag?.target?.nodeId === id ? bindDrag.target : null"
                        @locate="key => locateField(id, key)"
                        @copy="copyPath"
                        @bind="(key, event) => openBindingPicker(id, key, event)"
                        @unbind="key => unbind(id, key)"
                        @bind-start="(path, event) => startBindingDrag(path, event)"
                      />
                    </template>
                  </WorkflowNode>
                </template>
                <template #edge-workflow="edgeProps">
                  <WorkflowEdge
                    :id="edgeProps.id"
                    :source-x="edgeProps.sourceX"
                    :source-y="edgeProps.sourceY"
                    :target-x="edgeProps.targetX"
                    :target-y="edgeProps.targetY"
                    :source-position="edgeProps.sourcePosition"
                    :target-position="edgeProps.targetPosition"
                    :marker-end="edgeProps.markerEnd"
                    :active="activeEdges.has(edgeProps.id)"
                  />
                </template>
                <Background />
                <Controls :show-interactive="false" />
                <MiniMap pannable zoomable />
              </VueFlow>
              <svg v-if="bindDrag" class="bind-preview">
                <path :d="bindPreviewPath" :class="{ invalid: bindDrag.target && !bindDrag.target.valid }" />
              </svg>
              <NSpace class="tools">
                <template v-if="editable">
                  <NButton size="small" :disabled="!timeline.canUndo" @click="travel('undo')">
                    {{ $t('workflow.undo') }}
                  </NButton>
                  <NButton size="small" :disabled="!timeline.canRedo" @click="travel('redo')">
                    {{ $t('workflow.redo') }}
                  </NButton>
                </template>
                <NButton
                  size="small"
                  :type="followRun ? 'primary' : 'default'"
                  data-testid="follow-run"
                  @click="followRun = !followRun"
                >
                  {{ $t(followRun ? 'workflow.followRun' : 'workflow.followRunPaused') }}
                </NButton>
              </NSpace>
            </main>
          </div>
        </NTabPane>
        <NTabPane name="runs" :tab="$t('workflow.runs')" display-directive="show">
          <RunPanel
            :detail="detail"
            :catalog="catalog"
            :started="historyRun ?? debugRun"
            :active="tab === 'runs'"
            @snapshot="applyRunSnapshot"
          />
        </NTabPane>
      </NTabs>
      <NDrawer
        :show="Boolean(selected)"
        :width="410"
        @update:show="
          v => {
            if (!v) selectedId = '';
          }
        "
      >
        <NDrawerContent v-if="selected" closable :title="spec?.title ?? selected.type">
          <small>{{ selected.id }}</small>
          <NButton
            data-testid="node-debug"
            :disabled="!editable || !valid || (!dirty && detail?.version.status !== 'draft')"
            @click="openNodeDebug(selected.id)"
          >
            {{ $t('workflow.nodeDebug') }}
          </NButton>
          <NAlert v-if="spec?.recommendation" type="info" class="my-3">
            {{ $t(spec.recommendation) }}
          </NAlert>
          <component
            :is="renderers.panel(selected.type)"
            :key="selected.id"
            :schema="configSchema"
            :mapping-sources="selected.type === 'script' ? refs : undefined"
            :sources="selected.type === 'end' ? refs : undefined"
            :condition-sources="selected.type === 'branch' ? refs : undefined"
            :catalog="selected.type === 'trigger.action_event' ? catalog : undefined"
            :value="selected.config"
            :disabled="!editable"
            @change="updateConfig"
          />
          <SchemaForm
            v-if="spec?.input?.properties"
            :schema="spec.input"
            :value="isObject(selected.config.arguments) ? selected.config.arguments : {}"
            :mapping="isObject(selected.config.mapping) ? selected.config.mapping : {}"
            :sources="refs"
            :disabled="!editable"
            :node-id="selected.id"
            :bindings="drawerBindings"
            :drag-active="Boolean(bindDrag)"
            :drop-target="bindDrag?.target?.nodeId === selected.id ? bindDrag.target : null"
            @change="v => updateConfig({ ...selected!.config, arguments: v })"
            @map="v => updateConfig({ ...selected!.config, mapping: v })"
            @bind="(key, event) => openBindingPicker(selected!.id, key, event)"
            @unbind="key => unbind(selected!.id, key)"
          />
          <OutputSchemaTree :schema="spec?.output" :node-id="selected.id" @copy="copyPath" />
          <NodeSnapshot
            v-if="records[selected.id]"
            :record="records[selected.id]"
            :input="spec?.input"
            :output="spec?.output"
          />
        </NDrawerContent>
      </NDrawer>
      <NDrawer
        :show="Boolean(inspected)"
        :width="410"
        @update:show="
          v => {
            if (!v) inspectedId = '';
          }
        "
      >
        <NDrawerContent v-if="inspected" closable :title="labels.get(inspectedId) ?? inspected.type">
          <NodeInspector
            :key="code + inspected.id"
            :code="code"
            :node-id="inspected.id"
            :graph="graph"
            :catalog="catalog"
            :live="records[inspected.id] ?? null"
            :active-run="activeRun"
            :debug-disabled="!editable || !valid || (!dirty && detail?.version.status !== 'draft')"
            @debug="openNodeDebug(inspected!.id)"
          />
        </NDrawerContent>
      </NDrawer>
      <NodeDebug
        v-if="nodeDebugOpen && detail && debugNodeId"
        :key="code + debugNodeId"
        :code="code"
        :node-id="debugNodeId"
        :graph="graph"
        :catalog="catalog"
        :disabled="!editable"
        :prepare="prepareNodeDebug"
        @close="nodeDebugOpen = false"
        @started="nodeDebugStarted"
      />
      <NPopover
        v-if="bindPicker"
        :show="Boolean(bindPicker)"
        :x="bindPicker?.x"
        :y="bindPicker?.y"
        trigger="manual"
        placement="bottom-start"
        :width="320"
        @clickoutside="bindPicker = null"
      >
        <div class="binding-picker">
          <h4>{{ $t('workflow.bindPickerTitle') }}</h4>
          <NTree
            :key="pickerSession"
            block-line
            selectable
            :data="pickerOptions"
            :default-expanded-keys="pickerExpanded"
            @update:selected-keys="keys => pickBinding(keys as string[])"
          />
        </div>
      </NPopover>
    </template>
  </div>
</template>

<style scoped lang="scss">
.editor {
  display: flex;
  flex-direction: column;
  min-height: 0;
  padding: 0 16px;
}
header {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 0;
}
h2 {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
}
.run-glance {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: rgb(var(--primary-color));
}
.glance-track {
  display: inline-flex;
  width: 72px;
  height: 4px;
  overflow: hidden;
  border-radius: 999px;
  background-color: rgb(var(--primary-color) / 18%);
}
.glance-track i {
  height: 100%;
  border-radius: 999px;
  background-color: rgb(var(--primary-color));
  transition: width 0.3s ease;
}
.glance-time {
  opacity: 0.75;
}
.glance-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 10px;
  border: none;
  border-radius: 999px;
  font-size: 12px;
  line-height: 18px;
  cursor: pointer;
}
.glance-pill.succeeded {
  background-color: rgb(var(--success-color) / 14%);
  color: rgb(var(--success-color));
}
.glance-pill.failed {
  background-color: rgb(var(--error-color) / 14%);
  color: rgb(var(--error-color));
}
.glance-pill.cancelled {
  background-color: rgba(137, 147, 165, 0.16);
  color: inherit;
}
.workspace {
  display: flex;
  height: calc(100dvh - 155px);
  min-height: 360px;
}
.palette {
  flex-shrink: 0;
  width: 240px;
  overflow-y: auto;
  padding: 12px 12px 12px 0;
  border-right: 1px solid #8993a540;
  @include scrollbar();

  .dark &::-webkit-scrollbar-thumb {
    background-color: rgba(255, 255, 255, 0.5);
  }
}
.palette h4 {
  margin: 14px 0 4px;
  font-size: 13px;
  font-weight: 600;
}
.palette-search {
  position: sticky;
  top: -12px;
  z-index: 2;
  padding: 12px 0 8px;
  background-color: rgb(var(--container-bg-color));
}
.palette-empty {
  margin: 24px 0;
}
.palette-group {
  margin-top: 4px;
}
.group-header {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 8px 6px;
  border: none;
  border-radius: 6px;
  background: transparent;
  font-size: 13px;
  font-weight: 600;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.group-header:hover {
  background-color: rgba(137, 147, 165, 0.14);
}
.group-icon {
  flex-shrink: 0;
  font-size: 16px;
}
.group-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.group-count {
  flex-shrink: 0;
  padding: 0 7px;
  border-radius: 999px;
  background-color: rgba(137, 147, 165, 0.2);
  font-size: 11px;
  font-weight: 500;
  line-height: 18px;
}
.group-arrow {
  flex-shrink: 0;
  font-size: 16px;
  transition: transform 0.25s ease;
}
.palette-group.open .group-arrow {
  transform: rotate(180deg);
}
.group-body {
  display: grid;
  grid-template-rows: 0fr;
  transition: grid-template-rows 0.25s ease;
}
.palette-group.open .group-body {
  grid-template-rows: 1fr;
}
.group-body-inner {
  min-height: 0;
  overflow: hidden;
  visibility: hidden;
  transition: visibility 0.25s;
}
.palette-group.open .group-body-inner {
  visibility: visible;
}
.palette-entry {
  cursor: grab;
}
.entry-label {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
}
.entry-icon {
  flex-shrink: 0;
  font-size: 14px;
}
.entry-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: left;
}
.entry-title mark {
  padding: 0;
  border-radius: 2px;
  background-color: rgba(255, 193, 7, 0.45);
  color: inherit;
}
.entry-grip {
  flex-shrink: 0;
  opacity: 0;
  transition: opacity 0.15s;
}
.palette-entry:hover .entry-grip {
  opacity: 0.55;
}
.canvas {
  position: relative;
  flex: 1;
  min-width: 0;
}
.bind-preview {
  position: absolute;
  inset: 0;
  z-index: 6;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
.bind-preview path {
  fill: none;
  stroke: #4785cf;
  stroke-width: 2;
  stroke-dasharray: 6 4;
}
.bind-preview path.invalid {
  stroke: #d03050;
}
.binding-picker {
  max-height: 320px;
  overflow-y: auto;
}
.binding-picker h4 {
  margin: 0 0 6px;
  font-size: 13px;
  font-weight: 600;
}
.tools {
  position: absolute;
  top: 12px;
  left: 12px;
  z-index: 5;
}
</style>
