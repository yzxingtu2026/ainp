<script setup lang="ts">
import { computed, h, ref, watch, onScopeDispose, onMounted, nextTick, shallowRef, triggerRef } from 'vue';
import { useRoute, useRouter, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { Icon } from '@iconify/vue';
import { addEdge, Background, Controls, MiniMap, VueFlow } from '@xyflow/vue';
import type { Connection, Edge, VueFlowInstance } from '@xyflow/vue';
import '@xyflow/vue/style.css';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Connector, Detail, NodeRun, Run } from '@/service/api/workflows';
import {
  fromCanvas,
  history,
  toCanvas,
  duplicateNode,
  nodeNameLimit,
  nodeDescriptionLimit,
  readJson,
  writeJson,
  isObject,
  validConnection
} from '@/utils/workflow/graph';
import type { CanvasNode, Graph, Values } from '@/utils/workflow/graph';
import { useAuth } from '@/hooks/business/auth';
import { useAuthStore } from '@/store/modules/auth';
import { $t } from '@/locales';
import {
  branchDraftIssue,
  describe,
  endDraftIssue,
  paletteActions,
  panelConfigSchema,
  projectCapability,
  validDraft
} from './catalog';
import { bindingDisplay, cardFields, pickerTree } from './labels';
import { nodeTitle } from './node-title';
import { bindPlan, edgeDependents, unbindPlan } from './binding';
import type { BindTarget } from './binding';
import { copyPlainText } from '@/components/ai/clipboard';
import { getAdminApplication } from '@/composition/runtime';
import { workflowRenderers } from './node-renderers';
import WorkflowNode from './workflow-node.vue';
import WorkflowEdge from './workflow-edge.vue';
import NodeCardFields from './node-card-fields.vue';
import OutputSchemaTree from './output-schema-tree.vue';
import { categoryIcon, fallbackGroupIcon } from './node-icons';
import { paletteOpen } from './palette-state';
import type { PaletteEntry, PaletteGroup } from './palette-state';
import PaletteGroups from './palette-groups.vue';
import WorkflowEdgeMarkers from './workflow-edge-markers.vue';
import { offscreenCenter, quickConnectEdge, quickConnectPoint } from '@/utils/workflow/quick-connect';
import type { QuickHandle } from '@/utils/workflow/quick-connect';
import SchemaForm from './schema-form.vue';
import SourceCascade from './source-cascade.vue';
import RunPanel from './run-panel.vue';
import RunInput from './run-input.vue';
import NodeInspector from './node-inspector.vue';
import NodeResultPanel from './node-result-panel.vue';
import AttachmentPreview from '@/components/common/attachment-preview.vue';
import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import { accordion, defaultExpanded, expansionTransition } from '@/utils/workflow/result-panel';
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
const draftIssue = computed(
  () =>
    endDraftIssue(graph.value) ??
    (graph.value.nodes.some(node => branchDraftIssue(graph.value, node)) ? 'workflow.branchInvalid' : undefined)
);
const valid = computed(() => validDraft(graph.value, catalog.value));
const focusDescription = ref(false);
const canvasEl = ref<HTMLElement>();
const followRun = ref(true);
const now = ref(Date.now());
let clock: ReturnType<typeof setInterval> | undefined;
let failureNotified = '';
const runLive = computed(() => runActive(activeRun.value));
const skipped = computed(() =>
  skippedNodeIds(
    graph.value.nodes.map(node => node.id),
    records.value,
    activeRun.value
  )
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
        h(
          'span',
          { class: 'run-failure-link', onClick: () => openRunHistory(failedRun) },
          $t('workflow.runFailedToast')
        )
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
const nodeDebugDisabled = computed(
  () => !editable.value || !valid.value || (!dirty.value && detail.value?.version.status !== 'draft')
);
const statusText = computed(() =>
  saving.value
    ? $t('workflow.saving')
    : dirty.value
      ? $t('workflow.unsaved')
      : detail.value?.version.status === 'draft'
        ? $t('workflow.draft')
        : $t('workflow.published')
);
const statusTone = computed(() =>
  saving.value ? 'info' : dirty.value ? 'warning' : detail.value?.version.status === 'draft' ? 'neutral' : 'success'
);
const alertKind = computed(() =>
  saveFailed.value ? 'error' : draftIssue.value || (dirty.value && !valid.value) ? 'warning' : ''
);
const alertDismissed = ref(false);
watch(alertKind, () => {
  alertDismissed.value = false;
});
const workspaceEl = ref<HTMLElement>();
const panelNodeId = ref('');
const panelInput = ref(false);
function openNodeDebug(id: string) {
  panelNodeId.value = id;
  panelInput.value = true;
}
function togglePanel(id: string) {
  panelInput.value = false;
  panelNodeId.value = accordion(panelNodeId.value, id);
}
function autoExpandPanel(id: string) {
  if (panelNodeId.value) return;
  panelInput.value = false;
  panelNodeId.value = id;
}
function nodeDebugFinished(id: string, record: NodeRun | null, status: string) {
  panelInput.value = false;
  panelNodeId.value = defaultExpanded(record?.status ?? status) ? id : '';
}
const inspectorNodeId = ref('');
const inspectorOpen = ref(false);
function inspectHistory(id: string) {
  inspectorNodeId.value = id;
  inspectorOpen.value = true;
}
const mediaPreview = shallowRef<AttachmentUrlSource | null>(null);
const mediaPreviewOpen = ref(false);
function openMediaPreview(source: AttachmentUrlSource) {
  mediaPreview.value = source;
  mediaPreviewOpen.value = true;
}
watch(records, (next, previous) => {
  for (const [id, row] of Object.entries(next)) {
    const change = expansionTransition(previous?.[id], row);
    if (change === 'expand') {
      panelInput.value = false;
      panelNodeId.value = id;
    } else if (change === 'collapse' && panelNodeId.value === id && !panelInput.value) {
      panelNodeId.value = '';
    }
  }
});
watch(panelNodeId, id => {
  nodes.value = nodes.value.map(node =>
    (node.zIndex ?? 0) === (node.id === id ? 1001 : 0) ? node : { ...node, zIndex: node.id === id ? 1001 : 0 }
  );
});
function inspect(id: string, description = false) {
  focusDescription.value = description;
  selectedId.value = id;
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
  panelInput.value = false;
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
const configSchema = computed(() => (selected.value ? panelConfigSchema(selected.value, catalog.value) : {}));
const sourceTree = computed(() => pickerTree(graph.value, catalog.value, selectedId.value));
const labels = computed(() => new Map(graph.value.nodes.map(n => [n.id, nodeTitle(n, catalog.value)])));
const descriptions = computed(
  () => new Map(graph.value.nodes.map(n => [n.id, describe(n, catalog.value).description]))
);
const cards = computed(() => new Map(graph.value.nodes.map(n => [n.id, cardFields(n, catalog.value, graph.value)])));
function wideCard(id: string, kind: string) {
  if (renderers.card(kind)) return false;
  const card = cards.value.get(id);
  return Boolean(card?.inputs.length || card?.outputs.length);
}
function locateField(id: string, key: string) {
  inspect(id);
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
function categoryRank(category: string) {
  if (category === 'trigger') return 0;
  if (category === 'control') return 1;
  if (category === 'action') return 2;
  return 3;
}
function collectPalette(needle: string): PaletteGroup[] {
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
}
const palette = computed(() => collectPalette(search.value.trim().toLowerCase()));
const searching = computed(() => Boolean(search.value.trim()));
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
function selectNode(id: string) {
  nodes.value = nodes.value.map(n => (Boolean(n.selected) === (n.id === id) ? n : { ...n, selected: n.id === id }));
  edges.value = edges.value.map(e => (e.selected ? { ...e, selected: false } : e));
  canvasEl.value?.focus({ preventScroll: true });
}
function updateText(id: string, key: 'name' | 'description', value: string) {
  if (!editable.value) return;
  const limit = key === 'name' ? nodeNameLimit : nodeDescriptionLimit;
  nodes.value = nodes.value.map(n =>
    n.id === id ? { ...n, data: { ...n.data, [key]: [...value].slice(0, limit).join('') } } : n
  );
}
function duplicate(id: string) {
  const source = nodes.value.find(n => n.id === id);
  if (!editable.value || !source) return;
  const copy = duplicateNode(source, labels.value.get(id) ?? source.data.kind, $t('workflow.copySuffix'));
  if (sandbox.value?.nodes.includes(id)) sandbox.value = { ...sandbox.value, nodes: [...sandbox.value.nodes, copy.id] };
  nodes.value = [...nodes.value, copy];
  selectNode(copy.id);
}
function canvasKeydown(event: KeyboardEvent) {
  if (
    !editable.value ||
    event.isComposing ||
    !(event.metaKey || event.ctrlKey) ||
    event.altKey ||
    event.shiftKey ||
    event.key.toLowerCase() !== 'd' ||
    (event.target as HTMLElement)?.closest('input, textarea, [contenteditable="true"]')
  )
    return;
  const selection = nodes.value.filter(n => n.selected);
  if (selection.length !== 1) return;
  event.preventDefault();
  if (!event.repeat) duplicate(selection[0].id);
}
function removeNode(id: string) {
  if (editable.value) void flow.value?.deleteElements({ nodes: [{ id }] });
}
async function copyId(id: string) {
  if (await copyPlainText(id)) window.$message?.success($t('workflow.nodeIdCopied'));
  else window.$message?.warning($t('workflow.copyFailed'));
}
function updateConfig(config: Values) {
  if (!editable.value) return;
  nodes.value = nodes.value.map(n => (n.id === selectedId.value ? { ...n, data: { ...n.data, config } } : n));
}
const bindPicker = shallowRef<{ nodeId: string; key: string; x: number; y: number } | null>(null);
const pickerSession = ref(0);
const bindDrag = shallowRef<{
  path: string;
  from: { x: number; y: number };
  to: { x: number; y: number };
  target: { nodeId: string; key: string; valid: boolean; reason?: string } | null;
} | null>(null);
const pickerOptions = computed(() =>
  bindPicker.value ? pickerTree(graph.value, catalog.value, bindPicker.value.nodeId) : []
);
const drawerBindings = computed(() => {
  const node = selected.value;
  if (!node || !isObject(node.config.mapping)) return {};
  const properties = spec.value?.input?.properties ?? {};
  return Object.fromEntries(
    Object.entries(node.config.mapping).map(([key, path]) => [
      key,
      bindingDisplay(graph.value, catalog.value, node.id, path, properties[key])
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
function applyBinding(
  path: string,
  target: BindTarget,
  success: 'workflow.bindSuccess' | 'workflow.autoBindSuccess' = 'workflow.bindSuccess'
) {
  if (!editable.value) return;
  const plan = bindPlan(graph.value, path, target);
  if (!plan.ok) {
    window.$message?.warning($t(plan.reason));
    return;
  }
  const node = graph.value.nodes.find(n => n.id === target.nodeId);
  if (!node) return;
  setNodeConfig(target.nodeId, 'config' in plan ? plan.config : { ...node.config, mapping: plan.mapping });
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
  window.$message?.success($t(success));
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
function pickBinding(path: string) {
  const picker = bindPicker.value;
  if (!picker) return;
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
function createNode(kind: string, id: string, point?: { x: number; y: number }) {
  if (!editable.value) return undefined;
  if (kind === 'end' && nodes.value.some(n => n.data.kind === 'end')) {
    window.$message?.warning($t('workflow.endDuplicate'));
    return undefined;
  }
  const options = collectPalette('').flatMap(group => group.entries);
  const entry = options.find(item => item.kind === kind && item.id === id);
  if (!entry) return undefined;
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
  return node;
}
function add(kind: string, id: string, point?: { x: number; y: number }) {
  const node = createNode(kind, id, point);
  if (node) inspect(node.id);
}
const quickAdd = shallowRef<(QuickHandle & { x: number; y: number }) | null>(null);
const quickSearch = ref('');
const quickPalette = computed(() => {
  const state = quickAdd.value;
  if (!state) return [];
  return collectPalette(quickSearch.value.trim().toLowerCase()).map(group => ({
    ...group,
    entries: group.entries.map(entry => ({
      ...entry,
      disabled: !quickConnectEdge(graph.value, state, entry.kind, 'quick-preview')
    }))
  }));
});
function openQuickAdd(nodeId: string, payload: { handle: string; type: 'source' | 'target'; x: number; y: number }) {
  if (!editable.value) return;
  quickSearch.value = '';
  quickAdd.value = { nodeId, ...payload };
}
function quickAddEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !quickAdd.value) return;
  event.preventDefault();
  event.stopPropagation();
  quickAdd.value = null;
}
watch(quickAdd, open => {
  if (open) document.addEventListener('keydown', quickAddEscape, true);
  else document.removeEventListener('keydown', quickAddEscape, true);
});
async function ensureNodeVisible(id: string) {
  await nextTick();
  const instance = flow.value;
  const canvas = canvasEl.value;
  const node = nodes.value.find(item => item.id === id);
  if (!instance || !canvas || !node) return;
  const center = offscreenCenter(
    {
      x: node.position.x,
      y: node.position.y,
      width: node.measured?.width ?? 200,
      height: node.measured?.height ?? 80
    },
    instance.viewport.value,
    { width: canvas.clientWidth, height: canvas.clientHeight }
  );
  if (center) void instance.setCenter(center.x, center.y, { duration: 300, zoom: instance.viewport.value.zoom });
}
function pickQuickNode(entry: PaletteEntry) {
  const state = quickAdd.value;
  quickAdd.value = null;
  if (!state || !editable.value || entry.disabled) return;
  const anchor = nodes.value.find(n => n.id === state.nodeId);
  if (!anchor) return;
  const node = createNode(entry.kind, entry.id, quickConnectPoint(anchor.position, state.type));
  if (!node) return;
  const edge = quickConnectEdge(graph.value, state, entry.kind, node.id);
  if (!edge) return;
  edges.value = addEdge(
    { source: edge.source, target: edge.target, sourceHandle: edge.source_handle ?? null, targetHandle: 'input' },
    edges.value
  );
  selectedId.value = '';
  selectNode(node.id);
  void ensureNodeVisible(node.id);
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
const connecting = ref(false);
function connect(edge: Connection) {
  if (editable.value && validEdge(edge)) edges.value = addEdge(edge, edges.value);
}
function removeEdge(id: string) {
  if (!editable.value) return;
  edges.value = edges.value.filter(edge => edge.id !== id);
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
  panelNodeId.value = '';
  panelInput.value = false;
  inspectorOpen.value = false;
  inspectorNodeId.value = '';
  mediaPreviewOpen.value = false;
  mediaPreview.value = null;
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
  alertDismissed.value = false;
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
  if (!detail.value || !hasAuth('workflow.publish') || draftIssue.value || publishing.value) return;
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
  document.removeEventListener('keydown', quickAddEscape, true);
});
watch([code, () => auth.userInfo.tenantId, () => auth.userInfo.userId], load, { immediate: true });
</script>

<template>
  <div class="editor">
    <header>
      <NButton text size="small" @click="router.push('/ai/workflows')">
        <template #icon><Icon icon="mdi:arrow-left" /></template>
        {{ $t('common.back') }}
      </NButton>
      <h2>{{ detail?.name }}</h2>
      <small>{{ code }}</small>
      <template v-if="detail">
        <span class="status-pill" :class="statusTone">
          <i class="status-dot" />
          {{ statusText }}
        </span>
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
        <button
          v-if="debugRun && tab === 'canvas'"
          type="button"
          class="draft-pill"
          data-testid="draft-run-pill"
          @click="tab = 'runs'"
        >
          <i class="status-dot" />
          {{ $t(debugRun.trigger_source === 'node_debug' ? 'workflow.nodeDebug' : 'workflow.draftRunPill') }}
        </button>
        <div class="tab-segment" role="tablist">
          <button
            type="button"
            role="tab"
            data-testid="tab-canvas"
            :aria-selected="tab === 'canvas'"
            :class="{ active: tab === 'canvas' }"
            @click="tab = 'canvas'"
          >
            {{ $t('workflow.canvas') }}
          </button>
          <button
            type="button"
            role="tab"
            data-testid="tab-runs"
            :aria-selected="tab === 'runs'"
            :class="{ active: tab === 'runs' }"
            @click="tab = 'runs'"
          >
            {{ $t('workflow.runs') }}
          </button>
        </div>
        <NSpace class="ml-auto" align="center" :size="8" :wrap="false">
          <NTooltip v-if="editable" trigger="hover">
            <template #trigger>
              <span>
                <NButton
                  data-testid="draft-run"
                  quaternary
                  size="small"
                  :disabled="debugUnavailable"
                  :loading="debugBusy"
                  @click="debugOpen = true"
                >
                  <template #icon><Icon icon="mdi:play-outline" /></template>
                  {{ $t('workflow.draftRun') }}
                </NButton>
              </span>
            </template>
            {{
              $t(
                debugInvalid
                  ? (draftIssue ?? 'workflow.invalid')
                  : debugUnavailable
                    ? 'workflow.draftRunUnavailable'
                    : 'workflow.draftRunWarning'
              )
            }}
          </NTooltip>
          <NButton
            v-if="editable"
            quaternary
            size="small"
            :disabled="!dirty || !valid"
            :loading="saving"
            @click="persist"
          >
            <template #icon><Icon icon="mdi:content-save-outline" /></template>
            {{ $t('workflow.save') }}
          </NButton>
          <NButton
            v-if="hasAuth('workflow.publish')"
            type="primary"
            size="small"
            :loading="publishing"
            :disabled="saving || Boolean(draftIssue) || (dirty && !valid) || !unpublished"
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
      <div ref="workspaceEl" class="workspace">
        <main
          v-show="tab === 'canvas'"
          ref="canvasEl"
          class="canvas"
          tabindex="-1"
          @keydown="canvasKeydown"
          @dragover.prevent
          @drop.prevent="drop"
        >
          <WorkflowEdgeMarkers />
          <VueFlow
            v-model:nodes="nodes"
            v-model:edges="edges"
            fit-view
            snap-to-grid
            :snap-grid="[16, 16]"
            selection-on-drag
            :pan-on-drag="[1, 2]"
            :nodes-draggable="editable"
            :nodes-connectable="editable"
            :connect-on-click="false"
            :delete-key-code="editable ? ['Delete', 'Backspace'] : null"
            :edges-reconnectable="false"
            :is-valid-connection="validEdge"
            @init="flow = $event"
            @connect="connect"
            @connect-start="connecting = true"
            @connect-end="
              e => {
                connecting = false;
                if (e.connectionState.isValid === false) invalidEdge();
              }
            "
            @node-double-click="e => inspect(e.node.id)"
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
                :connecting="connecting"
                :description="descriptions.get(id)"
                :debug-disabled="nodeDebugDisabled"
                :motion="nodeMotion(records[id], skipped.has(id))"
                :duration="nodeDuration(records[id])"
                :wide="wideCard(id, data.kind)"
                :data-bind-node="id"
                :data-bind-key="['action', 'connector.call'].includes(data.kind) ? undefined : ''"
                @inspect="inspect(id)"
                @select="selectNode(id)"
                @debug="openNodeDebug(id)"
                @duplicate="duplicate(id)"
                @remove="removeNode(id)"
                @rename="value => updateText(id, 'name', value)"
                @edit-description="inspect(id, true)"
                @copy-id="copyId(id)"
                @quick-add="payload => openQuickAdd(id, payload)"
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
                    :branch="data.kind === 'branch'"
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
                <template #panel>
                  <NodeResultPanel
                    :code="code"
                    :node-id="id"
                    :graph="graph"
                    :catalog="catalog"
                    :debug-disabled="nodeDebugDisabled"
                    :expanded="panelNodeId === id"
                    :input="panelNodeId === id && panelInput"
                    :live="records[id] ?? null"
                    :active-run="activeRun"
                    :skipped="skipped.has(id)"
                    :prepare="prepareNodeDebug"
                    @toggle="togglePanel(id)"
                    @auto-expand="autoExpandPanel(id)"
                    @inspect="inspectHistory(id)"
                    @started="nodeDebugStarted"
                    @finished="(record, status) => nodeDebugFinished(id, record, status)"
                    @copy="copyPath"
                    @preview="openMediaPreview"
                  />
                </template>
              </WorkflowNode>
            </template>
            <template #edge-default="edgeProps">
              <WorkflowEdge
                v-bind="edgeProps"
                :editable="editable"
                :connecting="connecting"
                :active-flow="activeEdges.has(edgeProps.id)"
                @remove="removeEdge"
              />
            </template>
            <Background :gap="18" :size="0.8" />
            <Controls :show-interactive="false" />
            <MiniMap pannable zoomable />
          </VueFlow>
          <svg v-if="bindDrag" class="bind-preview">
            <path :d="bindPreviewPath" :class="{ invalid: bindDrag.target && !bindDrag.target.valid }" />
          </svg>
          <Transition name="wf-fade">
            <div
              v-if="alertKind && !alertDismissed"
              class="canvas-alert"
              :class="alertKind"
              role="alert"
              data-testid="canvas-alert"
            >
              <Icon
                :icon="alertKind === 'error' ? 'mdi:alert-circle-outline' : 'mdi:alert-outline'"
                class="alert-icon"
              />
              <span>{{ $t(saveFailed ? 'workflow.saveFailed' : (draftIssue ?? 'workflow.invalid')) }}</span>
              <NButton v-if="saveFailed" size="tiny" @click="guard() && load()">{{ $t('workflow.reload') }}</NButton>
              <button
                type="button"
                class="alert-close"
                :aria-label="$t('common.close')"
                :title="$t('common.close')"
                @click="alertDismissed = true"
              >
                <Icon icon="mdi:close" />
              </button>
            </div>
          </Transition>
          <div class="tools tool-buttons">
            <template v-if="editable">
              <NButton size="small" quaternary :disabled="!timeline.canUndo" @click="travel('undo')">
                <template #icon><Icon icon="mdi:undo-variant" /></template>
                {{ $t('workflow.undo') }}
              </NButton>
              <NButton size="small" quaternary :disabled="!timeline.canRedo" @click="travel('redo')">
                <template #icon><Icon icon="mdi:redo-variant" /></template>
                {{ $t('workflow.redo') }}
              </NButton>
            </template>
            <NButton
              size="small"
              quaternary
              :type="followRun ? 'primary' : 'default'"
              data-testid="follow-run"
              @click="followRun = !followRun"
            >
              <template #icon><Icon icon="mdi:crosshairs-gps" /></template>
              {{ $t(followRun ? 'workflow.followRun' : 'workflow.followRunPaused') }}
            </NButton>
          </div>
          <template v-if="editable">
            <Transition name="wf-panel">
              <button
                v-if="!paletteOpen"
                key="rail"
                type="button"
                class="palette-rail"
                data-testid="palette-expand"
                :title="$t('workflow.paletteExpand')"
                :aria-label="$t('workflow.paletteExpand')"
                @click="paletteOpen = true"
              >
                <Icon icon="mdi:chevron-double-right" />
              </button>
              <aside v-else key="panel" class="palette" data-testid="palette-panel" @dragover.stop @drop.stop>
                <div class="palette-head">
                  <span>{{ $t('workflow.paletteTitle') }}</span>
                  <button
                    type="button"
                    class="palette-collapse"
                    data-testid="palette-collapse"
                    :title="$t('workflow.paletteCollapse')"
                    :aria-label="$t('workflow.paletteCollapse')"
                    @click="paletteOpen = false"
                  >
                    <Icon icon="mdi:chevron-double-left" />
                  </button>
                </div>
                <div class="palette-scroll">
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
                  <PaletteGroups
                    :groups="palette"
                    :needle="search"
                    @pick="entry => add(entry.kind, entry.id)"
                    @drag="(event, entry) => drag(event, entry.id, entry.kind)"
                  />
                </div>
              </aside>
            </Transition>
          </template>
        </main>
        <div v-show="tab === 'runs'" class="runs-pane">
          <RunPanel
            :detail="detail"
            :catalog="catalog"
            :started="historyRun ?? debugRun"
            :active="tab === 'runs'"
            @snapshot="applyRunSnapshot"
          />
        </div>
      </div>
      <NDrawer
        :show="Boolean(selected)"
        :width="410"
        :to="workspaceEl"
        :show-mask="false"
        :block-scroll="false"
        :auto-focus="false"
        @update:show="
          v => {
            if (!v) selectedId = '';
          }
        "
      >
        <NDrawerContent v-if="selected" closable :title="spec?.title ?? selected.type">
          <NFormItem :label="$t('workflow.name')">
            <NInput
              :value="selected.name ?? ''"
              :placeholder="labels.get(selected.id)"
              :disabled="!editable"
              :maxlength="nodeNameLimit"
              :count-graphemes="value => [...value].length"
              @update:value="v => updateText(selected!.id, 'name', v)"
            />
          </NFormItem>
          <NFormItem :label="$t('workflow.nodeDescription')">
            <NInput
              type="textarea"
              :value="selected.description ?? ''"
              :disabled="!editable"
              :autofocus="focusDescription"
              :maxlength="nodeDescriptionLimit"
              :count-graphemes="value => [...value].length"
              @update:value="v => updateText(selected!.id, 'description', v)"
            />
          </NFormItem>
          <NAlert v-if="spec?.recommendation" type="info" class="my-3">
            {{ $t(spec.recommendation) }}
          </NAlert>
          <component
            :is="renderers.panel(selected.type)"
            :key="selected.id"
            :schema="configSchema"
            :mapping-sources="selected.type === 'script' ? sourceTree : undefined"
            :sources="['end', 'branch'].includes(selected.type) ? sourceTree : undefined"
            v-bind="
              selected.type === 'branch'
                ? {
                  graph,
                  nodeId: selected.id,
                  dropTarget: bindDrag?.target?.nodeId === selected.id ? bindDrag.target : null
                }
                : {}
            "
            :catalog="['trigger.action_event', 'branch'].includes(selected.type) ? catalog : undefined"
            :value="selected.config"
            :disabled="!editable"
            @change="updateConfig"
          />
          <SchemaForm
            v-if="spec?.input?.properties"
            :schema="spec.input"
            :value="isObject(selected.config.arguments) ? selected.config.arguments : {}"
            :mapping="isObject(selected.config.mapping) ? selected.config.mapping : {}"
            :sources="sourceTree"
            :disabled="!editable"
            :node-id="selected.id"
            :bindings="drawerBindings"
            :drag-active="Boolean(bindDrag)"
            :drop-target="bindDrag?.target?.nodeId === selected.id ? bindDrag.target : null"
            @change="v => updateConfig({ ...selected!.config, arguments: v })"
            @bind="(key, path) => applyBinding(path, { nodeId: selected!.id, key })"
            @convert="(key, path) => applyBinding(path, { nodeId: selected!.id, key }, 'workflow.autoBindSuccess')"
            @unbind="key => unbind(selected!.id, key)"
          />
          <OutputSchemaTree :schema="spec?.output" :node-id="selected.id" @copy="copyPath" />
        </NDrawerContent>
      </NDrawer>
      <NModal
        v-model:show="inspectorOpen"
        preset="card"
        :title="$t('workflow.inspector')"
        style="width: min(760px, 90vw)"
      >
        <NodeInspector
          v-if="inspectorOpen && inspectorNodeId"
          :key="code + inspectorNodeId"
          :code="code"
          :node-id="inspectorNodeId"
          :graph="graph"
          :catalog="catalog"
          :live="records[inspectorNodeId] ?? null"
          :active-run="activeRun"
          :debug-disabled="nodeDebugDisabled"
          @copy-id="copyId(inspectorNodeId)"
          @debug="
            inspectorOpen = false;
            openNodeDebug(inspectorNodeId);
          "
          @copy="copyPath"
          @preview="openMediaPreview"
        />
      </NModal>
      <AttachmentPreview v-model:show="mediaPreviewOpen" :attachment="mediaPreview" />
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
          <SourceCascade
            :key="pickerSession"
            :options="pickerOptions"
            @select="pickBinding"
            @close="bindPicker = null"
          />
        </div>
      </NPopover>
      <NPopover
        v-if="quickAdd"
        :show="Boolean(quickAdd)"
        :x="quickAdd.x"
        :y="quickAdd.y"
        trigger="manual"
        :placement="quickAdd.type === 'source' ? 'right-start' : 'left-start'"
        :width="280"
        :to="workspaceEl"
        :aria-label="$t('workflow.quickAddTitle')"
        @clickoutside="quickAdd = null"
      >
        <div
          class="quick-palette"
          role="dialog"
          :aria-label="$t('workflow.quickAddTitle')"
          data-testid="quick-palette"
          @keydown.esc.stop="quickAdd = null"
        >
          <div class="palette-search">
            <NInput
              v-model:value="quickSearch"
              size="small"
              clearable
              autofocus
              :placeholder="$t('workflow.search')"
              :aria-label="$t('workflow.search')"
            />
          </div>
          <div class="quick-scroll">
            <NEmpty
              v-if="quickSearch.trim() && !quickPalette.length"
              size="small"
              class="palette-empty"
              :description="$t('workflow.searchEmpty')"
            />
            <PaletteGroups :groups="quickPalette" :needle="quickSearch" :draggable="false" @pick="pickQuickNode" />
          </div>
        </div>
      </NPopover>
    </template>
  </div>
</template>

<style scoped lang="scss">
@use './editor-tokens.scss' as tokens;

.editor {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  padding: 0 16px;
  --workflow-menu-bg: var(--wf-surface, rgb(var(--container-bg-color)));
  --workflow-menu-text: rgb(var(--base-text-color));
  --workflow-menu-border: var(--wf-border, #8993a560);
  --workflow-menu-hover: #8993a528;
  --workflow-danger: rgb(var(--error-color));

  @include tokens.workflow-editor-tokens;
}
header {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  gap: 12px;
  padding: 6px 0;
}
h2 {
  margin: 0;
  overflow: hidden;
  font-size: 16px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 10px;
  border-radius: 999px;
  font-size: 12px;
  line-height: 18px;
  background: rgba(137, 147, 165, 0.14);
}
.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: rgba(137, 147, 165, 0.9);
}
.status-pill.info {
  color: rgb(var(--info-color));
  background: rgb(var(--info-color) / 12%);

  .status-dot {
    background: currentColor;
  }
}
.status-pill.warning {
  color: rgb(var(--warning-color));
  background: rgb(var(--warning-color) / 14%);

  .status-dot {
    background: currentColor;
  }
}
.status-pill.success {
  color: rgb(var(--success-color));
  background: rgb(var(--success-color) / 12%);

  .status-dot {
    background: currentColor;
  }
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
.draft-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 10px;
  border: none;
  border-radius: 999px;
  font-size: 12px;
  line-height: 18px;
  color: rgb(var(--warning-color));
  background: rgb(var(--warning-color) / 14%);
  cursor: pointer;
  transition: background-color var(--wf-duration) ease;

  .status-dot {
    background: currentColor;
  }
}
.draft-pill:hover {
  background: rgb(var(--warning-color) / 24%);
}
.tab-segment {
  display: inline-flex;
  gap: 2px;
  padding: 2px;
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.14);
}
.tab-segment button {
  padding: 3px 12px;
  border: none;
  border-radius: 999px;
  background: transparent;
  font-size: 12px;
  color: inherit;
  cursor: pointer;
  transition:
    background-color var(--wf-duration) ease,
    color var(--wf-duration) ease,
    box-shadow var(--wf-duration) ease;
}
.tab-segment button.active {
  background: rgb(var(--container-bg-color));
  color: rgb(var(--primary-color));
  font-weight: 600;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.12);
}
.workspace {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 360px;
}
.workspace :deep(.n-drawer) {
  top: var(--wf-edge-gap);
  right: var(--wf-edge-gap);
  bottom: var(--wf-edge-gap);
  height: auto;
  overflow: hidden;
  border: 1px solid var(--wf-border);
  border-radius: var(--wf-radius);
  background: var(--wf-surface);
  backdrop-filter: blur(var(--wf-blur));
  box-shadow: var(--wf-shadow-lift);
}
.runs-pane {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: 12px 0;
  @include scrollbar();
}
.palette-rail {
  position: absolute;
  top: var(--wf-edge-gap);
  bottom: var(--wf-edge-gap);
  left: var(--wf-edge-gap);
  z-index: 6;
  display: flex;
  justify-content: center;
  width: 36px;
  padding: 10px 0;
  color: inherit;
  cursor: pointer;
  transition: box-shadow var(--wf-duration) ease;

  @include tokens.workflow-floating-card;
}
.palette-rail:hover {
  box-shadow: var(--wf-shadow-lift);
}
.palette {
  position: absolute;
  top: var(--wf-edge-gap);
  bottom: var(--wf-edge-gap);
  left: var(--wf-edge-gap);
  z-index: 6;
  display: flex;
  flex-direction: column;
  width: 240px;

  @include tokens.workflow-floating-card;
}
.palette-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 12px 4px;
  font-size: 13px;
  font-weight: 600;
}
.palette-collapse {
  display: flex;
  padding: 2px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  cursor: pointer;
  transition: background-color var(--wf-duration) ease;
}
.palette-collapse:hover {
  background: rgba(137, 147, 165, 0.16);
}
.palette-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 0 12px 12px;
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
  top: 0;
  z-index: 2;
  padding: 6px 0 8px;
  background: var(--wf-surface);
  backdrop-filter: blur(var(--wf-blur));
}
.palette-empty {
  margin: 24px 0;
}
.quick-palette {
  display: flex;
  flex-direction: column;
  max-height: 320px;
}
.quick-palette .palette-search {
  position: static;
  padding: 0 0 6px;
  background: transparent;
  backdrop-filter: none;
}
.quick-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  @include scrollbar();
}
.canvas {
  position: relative;
  flex: 1;
  min-width: 0;
  --workflow-edge-active-color: #4785cf;
}
.canvas :deep(.vue-flow__controls) {
  left: 46px;
  margin: var(--wf-edge-gap);
  overflow: hidden;
  border: 1px solid var(--wf-border);
  border-radius: var(--wf-radius-small);
  backdrop-filter: blur(var(--wf-blur));
}
.canvas :deep(.vue-flow__controls-button) {
  transition: background-color var(--wf-duration) ease;
}
.canvas :deep(.vue-flow__controls-button:last-child) {
  border-bottom: none;
}
.canvas :deep(.vue-flow__minimap) {
  margin: var(--wf-edge-gap);
  overflow: hidden;
  border: 1px solid var(--wf-border);
  border-radius: var(--wf-radius-small);
  box-shadow: var(--wf-shadow);
  backdrop-filter: blur(var(--wf-blur));
}
.canvas-alert {
  position: absolute;
  top: var(--wf-edge-gap);
  left: 50%;
  z-index: 7;
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: min(560px, calc(100% - 140px));
  padding: 6px 12px;
  transform: translateX(-50%);
  font-size: 13px;

  @include tokens.workflow-floating-card;
}
.canvas-alert.error .alert-icon {
  color: rgb(var(--error-color));
}
.canvas-alert.warning .alert-icon {
  color: rgb(var(--warning-color));
}
.alert-icon {
  flex-shrink: 0;
  font-size: 16px;
}
.alert-close {
  display: flex;
  flex-shrink: 0;
  padding: 2px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  cursor: pointer;
  opacity: 0.65;
  transition:
    opacity var(--wf-duration) ease,
    background-color var(--wf-duration) ease;
}
.alert-close:hover {
  background: rgba(137, 147, 165, 0.16);
  opacity: 1;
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
  top: var(--wf-edge-gap);
  right: var(--wf-edge-gap);
  z-index: 5;
  padding: 4px;

  @include tokens.workflow-floating-card;
}
.tool-buttons {
  display: flex;
  align-items: center;
  gap: 4px;
}
.wf-fade-enter-active,
.wf-fade-leave-active {
  transition: opacity var(--wf-duration) ease;
}
.wf-fade-enter-from,
.wf-fade-leave-to {
  opacity: 0;
}
.wf-panel-enter-active,
.wf-panel-leave-active {
  transition:
    opacity var(--wf-duration) ease,
    transform var(--wf-duration) ease;
}
.wf-panel-enter-from,
.wf-panel-leave-to {
  opacity: 0;
  transform: translateX(-8px);
}
</style>
