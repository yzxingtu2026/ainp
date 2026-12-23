<script setup lang="ts">
import { computed, h, ref, watch, onScopeDispose, onMounted, nextTick, shallowRef, triggerRef } from 'vue';
import { useRoute, useRouter, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { Icon } from '@iconify/vue';
import { addEdge, Background, Controls, MiniMap, VueFlow } from '@xyflow/vue';
import type { Connection, Edge, NodeDragEvent, VueFlowInstance } from '@xyflow/vue';
import '@xyflow/vue/style.css';
import { usePageContextProvider } from '@/composables/page-context';
import { workflowReceipt } from '@/utils/workflow/copilot-receipt';
import { isAxiosError } from 'axios';
import { workflows } from '@/service/api/workflows';
import type { Catalog, Connector, Detail, NodeRun, Run } from '@/service/api/workflows';
import { getRequestErrorMessage, isRevisionConflictError } from '@/service/request';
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
  bindingSources,
  validConnection
} from '@/utils/workflow/graph';
import type { CanvasNode, Graph, GraphNode, Schema, Values } from '@/utils/workflow/graph';
import {
  bodyCanvasId,
  bodyInset,
  bodyOf,
  containerAt,
  containerSize,
  entryHandle,
  entryNode,
  placementIssue,
  rewriteConfigBindings,
  terminal,
  withinBody
} from '@/utils/workflow/iteration';
import { generationKind } from '@/utils/workflow/media';
import { argumentTemplateNode, httpTemplateKeys } from '@/utils/workflow/template';
import { iterationProgress } from '@/utils/workflow/iteration-runs';
import { newImageArguments } from './image-size';
import AgentOptions from './agent-options.vue';
import IterationPanel from './iteration-panel.vue';
import { useAuth } from '@/hooks/business/auth';
import { useAuthStore } from '@/store/modules/auth';
import { $t } from '@/locales';
import {
  branchDraftIssue,
  describe,
  endDraftIssue,
  iterationIssue,
  scopedBody,
  paletteActions,
  panelConfigSchema,
  pathSchema,
  projectCapability,
  validDraft
} from './catalog';
import { bindingDisplay, cardFields, pickerTree } from './labels';
import type { PickerOption } from './labels';
import SourceSelect from './source-select.vue';
import AppSelect from '@/components/common/app-select.vue';
import MediaFailure from './media-failure.vue';
import { mediaFailures } from './media-failure';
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
import { manualInput } from '@/utils/workflow/manual-input';
import RunInput from './run-input.vue';
import NodeInspector from './node-inspector.vue';
import NodeMetaEditor from './node-meta-editor.vue';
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
  remoteConflict = ref(false),
  saving = ref(false),
  publishing = ref(false);
const renaming = ref(false),
  renameBusy = ref(false),
  renameDraft = ref('');
const renameInput = ref<HTMLInputElement>();
const timeline = shallowRef(history('')),
  records = shallowRef<Record<string, NodeRun>>({});
const activeRun = shallowRef<Run | null>(null);
const historyRun = shallowRef<Run | null>(null);
const graph = computed(() => fromCanvas(nodes.value, edges.value, sandbox.value));
const editorSnapshot = computed(() =>
  writeJson({
    graph: graph.value,
    entries: edges.value.filter(e => e.sourceHandle === entryHandle).map(e => [e.source, e.target])
  })
);
const dirty = computed(() => Boolean(detail.value) && editorSnapshot.value !== saved.value);
const editable = computed(() => hasAuth('workflow.update') && catalog.value.node_types.length > 0 && !publishing.value);
const contexts = computed(() => {
  const entries = new Map<string, { graph: Graph; node: GraphNode; parent?: string }>();
  for (const node of graph.value.nodes) {
    entries.set(node.id, { graph: graph.value, node });
    if (node.type !== 'iteration') continue;
    const body = scopedBody(graph.value, node, catalog.value);
    for (const child of body.nodes)
      entries.set(bodyCanvasId(node.id, child.id), { graph: body, node: child, parent: node.id });
  }
  return entries;
});
const loopIssues = computed(() => {
  const issues = new Map<string, NonNullable<ReturnType<typeof iterationIssue>>>();
  for (const node of graph.value.nodes.filter(n => n.type === 'iteration')) {
    const entry = entryNode(bodyOf(node.config));
    const connected =
      entry &&
      edges.value.some(
        e => e.source === node.id && e.sourceHandle === entryHandle && e.target === bodyCanvasId(node.id, entry.id)
      );
    const issue =
      iterationIssue(graph.value, node, catalog.value, true) ??
      (!connected ? 'workflow.iterationEntryInvalid' : undefined);
    if (issue) issues.set(node.id, issue);
  }
  return issues;
});
const loopSizes = computed(
  () =>
    new Map(
      nodes.value
        .filter(n => n.data.kind === 'iteration')
        .map(n => {
          const size = containerSize(nodes.value.filter(child => child.parentId === n.id));
          return [n.id, { width: size.width + 'px', height: size.height + 'px' }];
        })
    )
);
const editingBody = ref('');
function focusBody(id: string) {
  editingBody.value = id;
  const children = nodes.value.filter(n => n.parentId === id);
  void flow.value?.fitView({ nodes: children.length ? children : [{ id }], padding: 0.2 });
}
function bodyEmpty(id: string) {
  return !nodes.value.some(n => n.parentId === id);
}
const loopBodyTop = `${bodyInset.y}px`;
function setContext(id: string) {
  const node = nodes.value.find(n => n.id === id);
  editingBody.value = node?.parentId ?? (node?.data.kind === 'iteration' ? id : '');
}
const draftIssue = computed(
  () =>
    loopIssues.value.values().next().value ??
    endDraftIssue(graph.value, catalog.value) ??
    (graph.value.nodes.some(node => branchDraftIssue(graph.value, node, catalog.value))
      ? 'workflow.branchInvalid'
      : undefined)
);
const valid = computed(() => !loopIssues.value.size && validDraft(graph.value, catalog.value));
const savable = computed(() => valid.value || (!loopIssues.value.size && validDraft(graph.value, catalog.value, true)));
const metaEditor = ref<{ openDescription?: () => void }>();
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
const childRuns = shallowRef<NodeRun[]>([]);
const canvasRuns = computed(() => {
  const result = { ...records.value };
  const parents = new Map(Object.values(records.value).map(r => [r.id, r.node_id]));
  for (const row of childRuns.value) {
    const parent = parents.get(row.parent_run_id ?? '');
    if (!parent) continue;
    const id = bodyCanvasId(parent, row.node_id);
    if (!result[id] || (result[id].item_index ?? -1) <= (row.item_index ?? -1)) result[id] = row;
  }
  return result;
});
const canvasFailure = computed(
  () =>
    mediaFailures(
      [
        ...Object.values(records.value),
        ...childRuns.value.filter(row => Object.values(records.value).some(parent => parent.id === row.parent_run_id))
      ],
      graph.value,
      catalog.value
    )[0]
);
function locateFailure(id: string) {
  if (!contexts.value.has(id)) return;
  tab.value = 'canvas';
  selectNode(id);
  void ensureNodeVisible(id);
}
const loopProgress = computed(() => {
  const progress = new Map<string, string>();
  for (const node of graph.value.nodes) {
    const record = records.value[node.id];
    if (node.type === 'iteration' && record)
      progress.set(
        node.id,
        iterationProgress(record, childRuns.value, node, records.value, activeRun.value?.input_json)
      );
  }
  return progress;
});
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
  if (run?.status === 'failed' && !canvasFailure.value && failureNotified !== run.id) {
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
  saveFailed.value || remoteConflict.value
    ? 'error'
    : draftIssue.value || (dirty.value && !valid.value)
      ? 'warning'
      : ''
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
const mediaPreview = shallowRef<string | AttachmentUrlSource | null>(null);
const mediaPreviewOpen = ref(false);
function openMediaPreview(source: string | AttachmentUrlSource) {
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
  setContext(id);
  selectedId.value = id;
  if (description) void nextTick(() => metaEditor.value?.openDescription?.());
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

const selectedContext = computed(() => contexts.value.get(selectedId.value));
const selected = computed(() => selectedContext.value?.node);
function sourcesFor(id: string) {
  const context = contexts.value.get(id);
  return context ? pickerTree(context.graph, catalog.value, context.node.id) : [];
}
const spec = computed(() => selected.value && describe(selected.value, catalog.value, selectedContext.value?.graph));
const configSchema = computed(() => (selected.value ? panelConfigSchema(selected.value, catalog.value) : {}));
const sourceTree = computed(() => sourcesFor(selectedId.value));
const configTemplates = computed(() => {
  const kind = selected.value?.type;
  if (kind === 'http') return httpTemplateKeys;
  if (kind && argumentTemplateNode(kind) && configSchema.value.properties?.arguments) return ['arguments'];
  return undefined;
});
// Chips can still render while the drawer leaves after selection is cleared.
const templateDisplay = computed(() => {
  const context = selectedContext.value;
  if (!context) return undefined;
  return (path: string, target?: Schema) => bindingDisplay(context.graph, catalog.value, context.node.id, path, target);
});
const templateSample = computed(() => {
  if (!selectedContext.value) return undefined;
  const outputs: Values = {};
  for (const record of Object.values(canvasRuns.value))
    if (record.status === 'succeeded' && record.output_json !== undefined) outputs[record.node_id] = record.output_json;
  const index = canvasRuns.value[selectedId.value]?.item_index;
  return { input: activeRun.value?.input_json, nodes: outputs, index: index ?? undefined };
});
function convertBinding(key: string, text: string) {
  const config = selected.value!.config;
  const args = isObject(config.arguments) ? config.arguments : {};
  const mapping = isObject(config.mapping) ? config.mapping : {};
  updateConfig({ ...config, arguments: { ...args, [key]: text }, mapping: unbindPlan(mapping, key) });
}
const labels = computed(() => new Map([...contexts.value].map(([id, c]) => [id, nodeTitle(c.node, catalog.value)])));
const drawerTitle = computed(() => (selected.value ? (labels.value.get(selectedId.value) ?? selected.value.type) : ''));
const drawerTypeBadge = computed(
  () =>
    spec.value?.capability?.name ?? spec.value?.action?.name ?? spec.value?.type?.title ?? selected.value?.type ?? ''
);
const descriptions = computed(
  () => new Map([...contexts.value].map(([id, c]) => [id, describe(c.node, catalog.value).description]))
);
const cards = computed(
  () => new Map([...contexts.value].map(([id, c]) => [id, cardFields(c.node, catalog.value, c.graph)]))
);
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
      target.closest('details')?.setAttribute('open', '');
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
function collectPalette(needle: string, parent = editingBody.value): PaletteGroup[] {
  const meta = new Map((catalog.value.groups ?? []).map(group => [group.kind + ':' + group.id, group]));
  const groups = new Map<string, PaletteGroup>();
  const collect = (kind: 'category' | 'capability' | 'connector', id: string, entry: PaletteEntry) => {
    const key = kind + ':' + id;
    const info = meta.get(key);
    const title =
      id === 'loop-control'
        ? $t('workflow.iterationControl')
        : kind === 'connector'
          ? $t('workflow.connectors')
          : (info?.title ?? id);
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
    if (placementIssue(n.id, Boolean(parent))) continue;
    collect('category', terminal(n.id) ? 'loop-control' : n.category, { id: n.id, kind: n.id, title: n.title });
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
function restore(text: string, entries?: [string, string][]) {
  restoring = true;
  const model = toCanvas(readJson(text) as Graph);
  sandbox.value = model.sandbox;
  nodes.value = model.nodes;
  edges.value = entries
    ? [
        ...model.edges.filter(e => e.sourceHandle !== entryHandle),
        ...entries.map(([source, target]) => ({
          id: crypto.randomUUID(),
          source,
          target,
          sourceHandle: entryHandle,
          targetHandle: 'input'
        }))
      ]
    : model.edges;
  void nextTick(() => {
    restoring = false;
  });
}
function remember() {
  timeline.value.record(editorSnapshot.value);
  triggerRef(timeline);
}
function travel(direction: 'undo' | 'redo') {
  const state = readJson(timeline.value[direction]()) as { graph: Graph; entries: [string, string][] };
  restore(writeJson(state.graph), state.entries);
  if (!nodes.value.some(n => n.id === editingBody.value)) editingBody.value = '';
  triggerRef(timeline);
}
watch(
  editorSnapshot,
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
  const context = contexts.value.get(id);
  if (!context) return;
  const copy = duplicateNode(
    { ...source, data: { ...source.data, config: context.node.config } },
    labels.value.get(id) ?? source.data.kind,
    $t('workflow.copySuffix')
  );
  if (sandbox.value?.nodes.includes(id)) sandbox.value = { ...sandbox.value, nodes: [...sandbox.value.nodes, copy.id] };
  if (source.parentId) {
    copy.data.localId = copy.id;
    copy.id = bodyCanvasId(source.parentId, copy.id);
    copy.parentId = source.parentId;
    copy.extent = 'parent';
  }
  nodes.value = [...nodes.value, copy];
  if (copy.data.kind === 'iteration') {
    const model = toCanvas({
      schema_version: 1,
      nodes: [{ ...context.node, id: copy.id, config: copy.data.config }],
      edges: []
    });
    copy.data.bodyOffset = model.nodes[0].data.bodyOffset;
    nodes.value = [...nodes.value, ...model.nodes.filter(n => n.parentId)];
    edges.value = [...edges.value, ...model.edges.map(edge => ({ ...edge, id: crypto.randomUUID() }))];
  }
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
function nodesDeleted(deleted: CanvasNode[]) {
  if (deleted.some(n => n.data.kind === 'iteration')) window.$message?.warning($t('workflow.iterationDeleted'));
  if (deleted.some(n => n.id === editingBody.value)) editingBody.value = '';
}
function removeNode(id: string) {
  if (editable.value) void flow.value?.deleteElements({ nodes: [{ id }] });
}
async function copyId(id: string) {
  if (await copyPlainText(contexts.value.get(id)?.node.id ?? id)) window.$message?.success($t('workflow.nodeIdCopied'));
  else window.$message?.warning($t('workflow.copyFailed'));
}
function updateConfig(config: Values) {
  if (!editable.value) return;
  const previous = selected.value;
  const renames: [string, string][] = [];
  const variableRenames: [string, string][] = [];
  if (previous?.type === 'iteration') {
    const before = isObject(previous.config.output) ? previous.config.output : {};
    const after = isObject(config.output) ? config.output : {};
    const oldModes = isObject(previous.config.output_modes) ? previous.config.output_modes : {};
    const newModes = isObject(config.output_modes) ? config.output_modes : {};
    for (const [oldName, path] of Object.entries(before)) {
      if (oldName in after) continue;
      const replacement = Object.entries(after).find(
        ([name, source]) =>
          source === path && String(newModes[name] ?? 'collect') === String(oldModes[oldName] ?? 'collect')
      )?.[0];
      if (replacement)
        renames.push(['$nodes/' + previous.id + '/' + oldName, '$nodes/' + previous.id + '/' + replacement]);
    }
    const oldVars = isObject(previous.config.variables) ? previous.config.variables : {};
    const newVars = isObject(config.variables) ? config.variables : {};
    for (const [name, declaration] of Object.entries(oldVars)) {
      if (name in newVars) continue;
      const replacement = Object.entries(newVars).find(([, value]) => value === declaration)?.[0];
      if (replacement) variableRenames.push(['$vars/' + name, '$vars/' + replacement]);
    }
  }
  nodes.value = nodes.value.map(n => {
    const next = n.id === selectedId.value ? config : n.data.config;
    const rewritten =
      n.id === selectedId.value
        ? next
        : [...renames, ...(n.parentId === selectedId.value ? variableRenames : [])].reduce(
            (value, [from, to]) => rewriteConfigBindings(n.data.kind, value, from, to),
            next
          );
    const finalConfig =
      n.parentId === selectedId.value && n.data.kind === 'iteration.set_variable'
        ? {
            ...rewritten,
            target:
              variableRenames.find(([from]) => from === '$vars/' + rewritten.target)?.[1].slice('$vars/'.length) ??
              rewritten.target
          }
        : rewritten;
    return finalConfig === n.data.config ? n : { ...n, data: { ...n.data, config: finalConfig } };
  });
}
const loopComposer = ref<{ targetId: string | null; loopId: string | null } | null>(null);
const loopChoice = ref<string | null>(null);
const loopField = ref('');
const loopTargetField = ref('');
const loopMode = ref('collect');
const loopSourceSchema = computed(() => {
  const value = loopChoice.value;
  if (!value?.startsWith('@loop/')) return undefined;
  const [, encoded, ...parts] = value.split('/');
  const loop = graph.value.nodes.find(node => node.id === decodeURIComponent(encoded));
  return loop ? pathSchema(scopedBody(graph.value, loop, catalog.value), catalog.value, parts.join('/')) : undefined;
});
const loopResultType = computed(() => {
  const source = loopSourceSchema.value;
  if (!source) return 'any';
  if (loopMode.value === 'collect') return `${source.type ?? 'any'}[]`;
  if (loopMode.value === 'flatten') return `${source.items?.type ?? 'any'}[]`;
  return source.type ?? 'any';
});
const loopCandidates = computed(() => {
  const state = loopComposer.value;
  if (!state) return [];
  const reachable = state.targetId ? bindingSources(graph.value, state.targetId) : new Set<string>();
  return graph.value.nodes.filter(
    node => node.type === 'iteration' && (node.id === state.loopId || reachable.has(node.id))
  );
});
const loopPickerOptions = computed<PickerOption[]>(() => {
  const remap = (option: PickerOption, prefix: string): PickerOption => ({
    ...option,
    key: prefix + option.key,
    ...(option.arrayBase ? { arrayBase: prefix + option.arrayBase } : {}),
    ...(option.children ? { children: option.children.map(child => remap(child, prefix)) } : {})
  });
  return loopCandidates.value.map(loop => ({
    key: '@loop/' + encodeURIComponent(loop.id),
    label: labels.value.get(loop.id) ?? loop.name ?? loop.id,
    children: pickerTree(scopedBody(graph.value, loop, catalog.value), catalog.value, null).map(option =>
      remap(option, '@loop/' + encodeURIComponent(loop.id) + '/')
    )
  }));
});
function openLoopComposer(targetId: string | null, loopId: string | null = null) {
  if (!editable.value) return;
  loopChoice.value = null;
  loopField.value = '';
  loopTargetField.value = '';
  loopMode.value = 'collect';
  loopComposer.value = { targetId, loopId };
}
function chooseLoopSource(value: string | null) {
  loopChoice.value = value;
  const path = value?.split('/').slice(2).join('/') ?? '';
  const suggestion = decodeURIComponent(path.split('/').at(-1) ?? '').replace(/[^a-zA-Z0-9_]/g, '_');
  loopField.value = /^[a-zA-Z_]/.test(suggestion) ? suggestion : 'images';
  loopTargetField.value = loopField.value;
}
function saveLoopBinding() {
  const state = loopComposer.value;
  const choice = loopChoice.value;
  if (!state || !choice || !choice.startsWith('@loop/') || !editable.value) return;
  const [, encoded, ...parts] = choice.split('/');
  const loopId = decodeURIComponent(encoded);
  const path = parts.join('/');
  if (!path.startsWith('$nodes/') || !loopField.value.trim()) return;
  const loop = graph.value.nodes.find(node => node.id === loopId);
  if (!loop || !pathSchema(scopedBody(graph.value, loop, catalog.value), catalog.value, path)) return;
  if (loopMode.value === 'flatten' && loopSourceSchema.value?.type && loopSourceSchema.value.type !== 'array') return;
  const output = isObject(loop.config.output) ? loop.config.output : {};
  const modes = isObject(loop.config.output_modes) ? loop.config.output_modes : {};
  let field = Object.entries(output).find(
    ([key, value]) => value === path && String(modes[key] ?? 'collect') === loopMode.value
  )?.[0];
  if (!field) {
    field = loopField.value.trim();
    const base = field;
    let suffix = 2;
    while (field in output || field in (isObject(loop.config.variable_outputs) ? loop.config.variable_outputs : {}))
      field = base + suffix++;
  }
  const loopConfig = {
    ...loop.config,
    output: { ...output, [field]: path },
    output_modes: { ...modes, [field]: loopMode.value }
  };
  const target = state.targetId ? graph.value.nodes.find(node => node.id === state.targetId) : null;
  if (state.targetId && (!target || !loopTargetField.value.trim())) return;
  const targetConfig = target
    ? {
        ...target.config,
        mapping: {
          ...(isObject(target.config.mapping) ? target.config.mapping : {}),
          [loopTargetField.value.trim()]:
            '$nodes/' +
            loopId.replaceAll('~', '~0').replaceAll('/', '~1') +
            '/' +
            field.replaceAll('~', '~0').replaceAll('/', '~1')
        }
      }
    : null;
  nodes.value = nodes.value.map(node =>
    node.id === loopId
      ? { ...node, data: { ...node.data, config: loopConfig } }
      : target && node.id === target.id
        ? { ...node, data: { ...node.data, config: targetConfig! } }
        : node
  );
  loopComposer.value = null;
}
const bindPicker = shallowRef<{ nodeId: string; key: string; x: number; y: number } | null>(null);
const pickerSession = ref(0);
const bindDrag = shallowRef<{
  sourceParent?: string;
  path: string;
  from: { x: number; y: number };
  to: { x: number; y: number };
  target: { nodeId: string; key: string; valid: boolean; reason?: string } | null;
} | null>(null);
const pickerOptions = computed(() => (bindPicker.value ? sourcesFor(bindPicker.value.nodeId) : []));
const drawerBindings = computed(() => {
  const node = selected.value;
  if (!node || !isObject(node.config.mapping)) return {};
  const properties = spec.value?.input?.properties ?? {};
  return Object.fromEntries(
    Object.entries(node.config.mapping).map(([key, path]) => [
      key,
      bindingDisplay(selectedContext.value!.graph, catalog.value, node.id, path, properties[key])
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
  const context = contexts.value.get(target.nodeId);
  if (!context) return;
  const plan = bindPlan(context.graph, path, { ...target, nodeId: context.node.id }, catalog.value);
  if (!plan.ok) {
    window.$message?.warning($t(plan.reason));
    return;
  }
  const node = context.node;
  if (!node) return;
  setNodeConfig(target.nodeId, 'config' in plan ? plan.config : { ...node.config, mapping: plan.mapping });
  if (node.type === 'iteration' && !context.parent && path.startsWith('$nodes/')) {
    const source = (path.split('/')[1] ?? '').replaceAll('~1', '/').replaceAll('~0', '~');
    edges.value = edges.value.filter(edge => edge.target !== target.nodeId || edge.source === source);
  }
  if (plan.edge)
    edges.value = addEdge(
      {
        source: context.parent ? bodyCanvasId(context.parent, plan.edge.source) : plan.edge.source,
        target: target.nodeId,
        sourceHandle: plan.edge.source_handle ?? null,
        targetHandle: 'input'
      },
      edges.value
    );
  window.$message?.success($t(success));
}
function unbind(nodeId: string, key: string) {
  if (!editable.value) return;
  const node = contexts.value.get(nodeId)?.node;
  if (!node) return;
  if (node.type === 'iteration') {
    if (key !== 'input') return;
    setNodeConfig(nodeId, { ...node.config, input: '' });
  } else {
    if (!isObject(node.config.mapping)) return;
    setNodeConfig(nodeId, { ...node.config, mapping: unbindPlan(node.config.mapping, key) });
  }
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
    const context = contexts.value.get(candidate.nodeId);
    const plan =
      context && context.parent === state.sourceParent
        ? bindPlan(context.graph, state.path, { ...candidate, nodeId: context.node.id }, catalog.value)
        : { ok: false, reason: 'workflow.invalidEdge' };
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
  if (!state.target.valid && state.target.reason === 'workflow.invalidEdge') {
    invalidEdge();
    return;
  }
  applyBinding(state.path, { nodeId: state.target.nodeId, key: state.target.key });
}
function startBindingDrag(path: string, event: PointerEvent, sourceParent?: string) {
  if (!editable.value) return;
  const rect = (event.currentTarget as HTMLElement | null)?.getBoundingClientRect();
  const from = rect ? canvasPoint({ clientX: rect.right, clientY: rect.top + rect.height / 2 }) : canvasPoint(event);
  bindDrag.value = { path, sourceParent, from, to: canvasPoint(event), target: null };
  window.addEventListener('pointermove', bindingDragMove);
  window.addEventListener('pointerup', bindingDragEnd);
}
function createNode(kind: string, id: string, point?: { x: number; y: number }, parent = editingBody.value) {
  if (!editable.value) return undefined;
  const issue = placementIssue(kind, Boolean(parent));
  if (issue) {
    window.$message?.warning($t(issue));
    return;
  }
  if (kind === 'end' && nodes.value.some(n => n.data.kind === 'end')) {
    window.$message?.warning($t('workflow.endDuplicate'));
    return undefined;
  }
  const options = collectPalette('', parent).flatMap(group => group.entries);
  const entry = options.find(item => item.kind === kind && item.id === id);
  if (!entry) return undefined;
  const node: CanvasNode = {
    id: 'n-' + crypto.randomUUID(),
    type: 'workflow',
    position: point ?? { x: 32 + nodes.value.length * 32, y: 64 },
    data: { kind, config: entry.config ? { ...entry.config } : kind === 'action' ? { action_id: id } : {} }
  };
  const media = generationKind(
    kind,
    catalog.value.node_types.find(type => type.id === kind)
  );
  if (media) node.data.config.waive_confirmation = false;
  if (media === 'image') {
    const args = newImageArguments(catalog.value.media_models ?? []);
    if (Object.keys(args).length) node.data.config.arguments = args;
  }
  if (kind === 'agent') node.data.config = { mode: 'custom', output_mode: 'text' };
  if (kind === 'aggregate') node.data.config = { groups: [{ name: '', sources: [] }] };
  if (kind === 'iteration')
    node.data.config = {
      input: '',
      output: {},
      max_iterations: 100,
      on_item_error: 'fail',
      graph: { nodes: [], edges: [] }
    };
  if (kind === 'iteration.set_variable') {
    const loop = graph.value.nodes.find(item => item.id === parent && item.type === 'iteration');
    const variables = isObject(loop?.config.variables) ? loop.config.variables : {};
    const target = Object.keys(variables)[0] ?? '';
    node.data.config = { target, operation: 'set', value: null };
  }
  if (parent) {
    node.data.localId = node.id;
    node.id = bodyCanvasId(parent, node.id);
    node.parentId = parent;
    node.extent = 'parent';
    node.position = withinBody(
      point ?? { x: bodyInset.x + nodes.value.filter(n => n.parentId === parent).length * 64, y: bodyInset.y }
    );
  }
  if (kind === 'script') {
    node.data.config = { language: 'node', source: '' };
    sandbox.value = {
      nodes: [...new Set([...(sandbox.value?.nodes ?? []), parent || node.id])],
      actions: sandbox.value?.actions ?? []
    };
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
function entryTaken(id: string) {
  return edges.value.some(e => e.source === id && e.sourceHandle === entryHandle);
}
const quickPalette = computed(() => {
  const state = quickAdd.value;
  if (!state) return [];
  const context = contexts.value.get(state.nodeId);
  if (!context) return [];
  const entry = state.handle === entryHandle && context.node.type === 'iteration';
  const parent = entry ? state.nodeId : (context.parent ?? '');
  const taken = entry && entryTaken(state.nodeId);
  return collectPalette(quickSearch.value.trim().toLowerCase(), parent).map(group => ({
    ...group,
    entries: group.entries.map(item => ({
      ...item,
      disabled: !quickConnectEdge(
        context.graph,
        { ...state, nodeId: context.node.id },
        item.kind,
        'quick-preview',
        taken
      )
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
  const parent = nodes.value.find(n => n.id === node.parentId);
  const center = offscreenCenter(
    {
      x: node.position.x + (parent?.position.x ?? 0),
      y: node.position.y + (parent?.position.y ?? 0),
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
  const context = contexts.value.get(anchor.id);
  if (!context) return;
  const isEntry = state.handle === entryHandle && context.node.type === 'iteration';
  const parent = isEntry ? anchor.id : (context.parent ?? '');
  const node = createNode(
    entry.kind,
    entry.id,
    isEntry ? undefined : quickConnectPoint(anchor.position, state.type),
    parent
  );
  if (!node) return;
  const edge = quickConnectEdge(
    context.graph,
    { ...state, nodeId: context.node.id },
    entry.kind,
    node.data.localId ?? node.id,
    isEntry && entryTaken(anchor.id)
  );
  if (!edge) return;
  const canvasId = (local: string) => (parent ? bodyCanvasId(parent, local) : local);
  edges.value = addEdge(
    {
      source: isEntry ? anchor.id : canvasId(edge.source),
      target: canvasId(edge.target),
      sourceHandle: edge.source_handle ?? null,
      targetHandle: 'input'
    },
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
    const point = flow.value.screenToFlowPosition({ x: event.clientX, y: event.clientY });
    const container = containerAt(nodes.value, point);
    const local = container ? { x: point.x - container.position.x, y: point.y - container.position.y } : point;
    const added = createNode(kind, id, local, container?.id ?? '');
    if (added) inspect(added.id);
  } catch {
    return;
  }
}
function validEdge(edge: Connection | Edge) {
  const from = contexts.value.get(edge.source),
    to = contexts.value.get(edge.target);
  if (!from || !to) return false;
  if (edge.sourceHandle === entryHandle)
    return (
      from.node.type === 'iteration' &&
      to.parent === edge.source &&
      !edges.value.some(e => e.source === edge.source && e.sourceHandle === entryHandle && e.target !== edge.target) &&
      !to.graph.edges.some(e => e.target === to.node.id)
    );
  if (from.parent !== to.parent) return false;
  if (to.parent && edges.value.some(e => e.sourceHandle === entryHandle && e.target === edge.target)) return false;
  return validConnection(
    from.graph.nodes,
    from.graph.edges,
    { source: from.node.id, target: to.node.id, source_handle: edge.sourceHandle ?? undefined },
    edge.targetHandle,
    'id' in edge
  );
}
function invalidEdge() {
  window.$message?.warning($t('workflow.invalidEdge'));
}
let dragOrigin: CanvasNode['position'] | undefined;
function startDrag(e: NodeDragEvent<CanvasNode>) {
  dragOrigin = { ...e.node.position };
  dragging = true;
}
function stopDrag(e: NodeDragEvent<CanvasNode>) {
  const node = e.node;
  const pointer = 'changedTouches' in e.event ? e.event.changedTouches[0] : e.event;
  const point = pointer && flow.value?.screenToFlowPosition({ x: pointer.clientX, y: pointer.clientY });
  const parent = point && containerAt(nodes.value, point, node.id);
  if (node.parentId) {
    if (parent?.id !== node.parentId) window.$message?.warning($t('workflow.iterationMoveOut'));
    nodes.value = nodes.value.map(n =>
      n.id === node.id
        ? { ...n, position: withinBody(parent?.id === node.parentId ? node.position : (dragOrigin ?? node.position)) }
        : n
    );
  } else if (parent) {
    const issue = placementIssue(node.data.kind, true);
    if (issue || e.nodes.length > 1) {
      window.$message?.warning($t(issue ?? 'workflow.iterationMoveOne'));
      nodes.value = nodes.value.map(n => (n.id === node.id ? { ...n, position: dragOrigin ?? n.position } : n));
    } else {
      const localId = nodes.value.some(n => n.parentId === parent.id && n.data.localId === node.id)
        ? 'n-' + crypto.randomUUID()
        : node.id;
      const child: CanvasNode = {
        ...node,
        parentId: parent.id,
        extent: 'parent',
        id: bodyCanvasId(parent.id, localId),
        data: { ...node.data, localId },
        position: withinBody({ x: node.position.x - parent.position.x, y: node.position.y - parent.position.y })
      };
      nodes.value = [...nodes.value.filter(n => n.id !== node.id), child];
      edges.value = edges.value.filter(edge => edge.source !== node.id && edge.target !== node.id);
      if (sandbox.value?.nodes.includes(node.id))
        sandbox.value = {
          ...sandbox.value,
          nodes: [...new Set(sandbox.value.nodes.map(id => (id === node.id ? parent.id : id)))]
        };
      if (selectedId.value === node.id) selectedId.value = child.id;
      editingBody.value = parent.id;
    }
  }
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
  if (!removed.length) return;
  const broken = edgeDependents({ ...graph.value, edges: previous }, next);
  if (broken.length) window.$message?.warning($t('workflow.bindingEdgeRemoved', { count: broken.length }));
});
function pageContext(): Api.AI.PageContextEnvelope {
  const current = detail.value;
  const selectedNodes = nodes.value.filter(n => n.selected);
  const selectedEdges = edges.value.filter(e => e.selected);
  const count = selectedNodes.length + selectedEdges.length;
  const node = contexts.value.get(selectedNodes[0]?.id);
  const edge = selectedEdges[0];
  const source = edge && contexts.value.get(edge.source);
  const target = edge && contexts.value.get(edge.target);
  const state: NonNullable<Api.AI.PageContextEnvelope['ui_state']> = {
    workflow_id: current?.id || '',
    save_state: loading.value
      ? 'loading'
      : remoteConflict.value || saveFailed.value
        ? 'conflict'
        : saving.value || renameBusy.value
          ? 'saving'
          : dirty.value || dragging
            ? 'dirty'
            : 'saved',
    selection: count > 1 ? 'multiple' : 'none',
    scope: count ? '' : editingBody.value
  };
  if (count === 1 && node) Object.assign(state, { selection: 'node', node: node.node.id, scope: node.parent || '' });
  if (count === 1 && source && target) {
    Object.assign(state, {
      selection: edge.sourceHandle === entryHandle ? 'entry' : 'edge',
      scope: target.parent || '',
      source: source.node.id,
      target: target.node.id,
      handle: edge.sourceHandle || ''
    });
  }
  if (activeRun.value && hasAuth('workflow.run_get')) state.run_id = activeRun.value.id;
  return {
    schema_version: '1.0',
    page_type: 'workflow.editor',
    route_name: 'ai_workflow-editor',
    mode: 'edit',
    resource_refs: current
      ? [{ resource_type: 'workflow', resource_id: current.code, revision: String(current.revision) }]
      : [],
    ui_state: state
  };
}

function holdLocalChanges() {
  clearTimeout(timer);
  remoteConflict.value = true;
  alertDismissed.value = false;
}

usePageContextProvider(pageContext, queued => {
  if (queued) throw new Error($t('workflow.waitForRun'));
  if (
    !detail.value ||
    !hasAuth('workflow.get') ||
    loading.value ||
    saving.value ||
    renameBusy.value ||
    dirty.value ||
    dragging ||
    remoteConflict.value ||
    saveFailed.value
  )
    throw new Error($t('workflow.saveBeforeChat'));
  const current = generation;
  const workflowId = detail.value.id;
  return async (tool, result, isCurrent) => {
    const receipt = workflowReceipt(tool, result);
    const active = () =>
      current === generation &&
      isCurrent() &&
      hasAuth('workflow.get') &&
      detail.value?.id === workflowId &&
      receipt?.code === code.value;
    if (!receipt || !active() || receipt.revision <= (detail.value?.revision ?? 0)) return;
    if (dirty.value || saving.value || renameBusy.value || dragging || remoteConflict.value) return holdLocalChanges();
    const { data } = await workflows.get(receipt.code);
    if (!active()) return;
    if (!data) return holdLocalChanges();
    if (data.id !== workflowId || data.revision < receipt.revision || data.revision <= (detail.value?.revision ?? 0))
      return;
    if (dirty.value || saving.value || renameBusy.value || dragging || remoteConflict.value) return holdLocalChanges();
    // Keep VueFlow mounted so its viewport survives. Edge IDs are generated by array position.
    const selectedNodes = new Set(nodes.value.filter(n => n.selected).map(n => n.id));
    const selectedEdges = edges.value.filter(e => e.selected);
    clearTimeout(timer);
    restore(writeJson(data.version.graph_json));
    nodes.value = nodes.value.map(n => ({ ...n, selected: selectedNodes.has(n.id) }));
    edges.value = edges.value.map(e => ({
      ...e,
      selected: selectedEdges.some(
        old => old.source === e.source && old.target === e.target && old.sourceHandle === e.sourceHandle
      )
    }));
    if (!contexts.value.has(editingBody.value)) editingBody.value = '';
    detail.value = data;
    saved.value = editorSnapshot.value;
    timeline.value = history(saved.value);
    records.value = {};
    childRuns.value = [];
  };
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
  renaming.value = false;
  panelNodeId.value = '';
  panelInput.value = false;
  inspectorOpen.value = false;
  inspectorNodeId.value = '';
  mediaPreviewOpen.value = false;
  mediaPreview.value = null;
  activeRun.value = null;
  historyRun.value = null;
  saveFailed.value = false;
  remoteConflict.value = false;
  childRuns.value = [];
  selectedId.value = '';
  editingBody.value = '';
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
  saved.value = editorSnapshot.value;
  timeline.value = history(editorSnapshot.value);
  detail.value = result.data;
  if (
    hasAuth('workflow.connector_list') &&
    hasAuth('workflow.capability_preview') &&
    catalog.value.node_types.some(n => n.id === 'connector.call')
  ) {
    void listConnectors(1);
    const codes = new Set(
      [...contexts.value.values()]
        .map(c => c.node)
        .filter(n => n.type === 'connector.call')
        .map(n => String(n.config.connector_code))
    );
    for (const key of codes) void preview(key);
  }
}
async function persist() {
  if (remoteConflict.value) return false;
  if (inFlight) return inFlight;
  if (renameBusy.value) return false;
  if (!dirty.value) return true;
  if (!detail.value || !editable.value || !savable.value) return false;
  const current = generation,
    model = graph.value,
    snapshot = editorSnapshot.value;
  saving.value = true;
  saveFailed.value = false;
  inFlight = workflows
    .update(code.value, detail.value.revision, { graph_json: model })
    .then(({ data, error }) => {
      if (current !== generation || !detail.value) return false;
      if (!data) {
        if (isAxiosError(error) && Number(error.response?.data?.code) === 40004) holdLocalChanges();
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
  if (!remoteConflict.value && dirty.value && editable.value && savable.value && !dragging && !renameBusy.value)
    timer = setTimeout(() => void persist(), 650);
}
watch(editorSnapshot, () => {
  debugKey = crypto.randomUUID();
  records.value = {};
  saveFailed.value = false;
  schedule();
});
function startRename() {
  if (!editable.value || !detail.value || saving.value || renameBusy.value) return;
  renameDraft.value = detail.value.name;
  renaming.value = true;
  void nextTick(() => {
    renameInput.value?.focus();
    renameInput.value?.select();
  });
}
function cancelRename() {
  if (!renameBusy.value) renaming.value = false;
}
async function commitRename() {
  if (!renaming.value || renameBusy.value || !detail.value || !editable.value) return;
  const name = renameDraft.value.trim();
  if (!name || name === detail.value.name) {
    renaming.value = false;
    return;
  }
  renameBusy.value = true;
  const current = generation;
  try {
    if (inFlight) await inFlight;
    if (current !== generation || !detail.value || !editable.value) return;
    const { data, error } = await workflows.update(
      code.value,
      detail.value.revision,
      { name },
      { errorMode: 'custom' }
    );
    if (current !== generation || !detail.value) return;
    if (data) {
      detail.value.name = name;
      detail.value.revision = data.revision;
      renaming.value = false;
      return;
    }
    if (isRevisionConflictError(error)) {
      window.$message?.warning($t('workflow.renameConflict'));
      holdLocalChanges();
    } else {
      window.$message?.error(getRequestErrorMessage(error, $t('workflow.renameFailed')));
    }
  } finally {
    renameBusy.value = false;
    if (current === generation) schedule();
  }
}
async function publish() {
  if (!detail.value || !hasAuth('workflow.publish') || !valid.value || draftIssue.value || publishing.value) return;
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
function applyRunSnapshot(
  version: string,
  rows: Record<string, NodeRun>,
  snapshot?: Graph,
  run?: Run,
  children: NodeRun[] = []
) {
  const canvas = snapshot && toCanvas(snapshot);
  const sameGraph = !canvas || sameRunGraph(fromCanvas(canvas.nodes, canvas.edges, snapshot?.sandbox), graph.value);
  records.value = version === detail.value?.version.id && !dirty.value && sameGraph ? rows : {};
  childRuns.value = children;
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
watch([() => detail.value?.id, () => route.query.run], async ([id, runId], _, onCleanup) => {
  let stale = false;
  onCleanup(() => {
    stale = true;
  });
  if (!id || typeof runId !== 'string' || !hasAuth('workflow.run_get')) return;
  const { data } = await workflows.status(runId);
  if (!stale && detail.value?.id === id && hasAuth('workflow.run_get') && data?.workflow_id === id) {
    historyRun.value = data;
    tab.value = 'runs';
  }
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
      <input
        v-if="renaming"
        ref="renameInput"
        v-model="renameDraft"
        class="rename-input"
        maxlength="200"
        :disabled="renameBusy"
        :aria-label="$t('workflow.rename')"
        @keydown.enter.prevent="!$event.isComposing && commitRename()"
        @keydown.esc.prevent="cancelRename"
        @blur="commitRename"
      />
      <h2
        v-else
        :class="{ renamable: editable }"
        :title="editable ? $t('workflow.rename') : undefined"
        @click="startRename"
      >
        {{ detail?.name }}
      </h2>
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
          <NButton v-if="remoteConflict && alertDismissed" size="small" @click="guard() && load()">
            {{ $t('workflow.reload') }}
          </NButton>
          <NButton
            v-if="editable"
            quaternary
            size="small"
            :disabled="!dirty || !savable || remoteConflict"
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
            :disabled="remoteConflict || saving || Boolean(draftIssue) || !valid || !unpublished"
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
          :contract="manualInput(graph)"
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
          <MediaFailure
            v-if="canvasFailure && !alertKind"
            class="canvas-media-error"
            v-bind="canvasFailure"
            @locate="locateFailure"
          />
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
            @node-double-click="
              e => (contexts.get(e.node.id)?.node.type === 'iteration' ? focusBody(e.node.id) : inspect(e.node.id))
            "
            @node-click="e => setContext(e.node.id)"
            @pane-click="editingBody = ''"
            @nodes-delete="nodesDeleted"
            @node-drag-start="startDrag"
            @node-drag-stop="stopDrag"
            @move-start="followMoveStart"
          >
            <template #node-workflow="{ id, data, selected: active }">
              <WorkflowNode
                :kind="data.kind"
                :style="loopSizes.get(id)"
                :selected="active"
                :title="labels.get(id) ?? data.kind"
                :editable="editable"
                :connecting="connecting"
                :description="descriptions.get(id)"
                :debug-disabled="nodeDebugDisabled || Boolean(contexts.get(id)?.parent)"
                :motion="nodeMotion(canvasRuns[id], skipped.has(id))"
                :duration="nodeDuration(canvasRuns[id])"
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
                @focus-body="focusBody(id)"
              >
                <template v-if="renderers.card(data.kind)" #default>
                  <component
                    :is="renderers.card(data.kind)"
                    :config="data.config"
                    :title="labels.get(id) ?? data.kind"
                  />
                </template>
                <template v-if="data.kind === 'iteration'" #header-extra>
                  <span class="header-extra">
                    <span v-if="loopProgress.get(id)" class="loop-progress">{{ loopProgress.get(id) }}</span>
                    <NTooltip v-if="loopIssues.has(id)" trigger="hover">
                      <template #trigger>
                        <button
                          type="button"
                          class="loop-warning nodrag"
                          :aria-label="$t(loopIssues.get(id)!)"
                          @click.stop="inspect(id)"
                        >
                          <Icon icon="mdi:alert-circle" />
                        </button>
                      </template>
                      {{ $t(loopIssues.get(id)!) }}
                    </NTooltip>
                  </span>
                </template>
                <template v-if="!renderers.card(data.kind) && !terminal(data.kind)" #fields>
                  <NodeCardFields
                    :node-id="id"
                    :aggregate="data.kind === 'aggregate'"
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
                    @bind-start="(path, event) => startBindingDrag(path, event, contexts.get(id)?.parent)"
                  />
                  <div v-if="data.kind === 'iteration' && bodyEmpty(id)" class="loop-empty">
                    <span>{{ $t('workflow.iterationEmptyTitle') }}</span>
                    <span>{{ $t('workflow.iterationEmptyHint') }}</span>
                  </div>
                  <NButton
                    v-if="
                      data.kind === 'iteration' &&
                      !Object.keys(isObject(data.config.output) ? data.config.output : {}).length
                    "
                    size="tiny"
                    quaternary
                    class="nodrag"
                    :disabled="!editable"
                    @click.stop="openLoopComposer(null, id)"
                  >
                    {{ $t('workflow.iterationConfigureOutput') }}
                  </NButton>
                  <small
                    v-if="
                      data.kind === 'iteration' &&
                      !Object.keys(isObject(data.config.output) ? data.config.output : {}).length
                    "
                    class="text-xs opacity-60"
                  >
                    {{ $t('workflow.iterationOutputHint') }}
                  </small>
                  <NButton
                    v-if="contexts.get(id)?.parent && !terminal(data.kind)"
                    size="tiny"
                    quaternary
                    class="nodrag"
                    :disabled="!editable"
                    @click.stop="openLoopComposer(null, contexts.get(id)!.parent)"
                  >
                    {{ $t('workflow.iterationAddOutput') }}
                  </NButton>
                </template>
                <template v-if="!contexts.get(id)?.parent" #panel>
                  <NodeResultPanel
                    :code="code"
                    :node-id="id"
                    :graph="graph"
                    :catalog="catalog"
                    :debug-disabled="nodeDebugDisabled"
                    :expanded="panelNodeId === id"
                    :input="panelNodeId === id && panelInput"
                    :live="records[id] ?? null"
                    :hide-error="
                      !!canvasFailure &&
                      (records[id]?.id === canvasFailure.record.parent_run_id ||
                        records[id]?.id === canvasFailure.record.id)
                    "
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
              <span>
                {{
                  $t(
                    remoteConflict
                      ? 'workflow.remoteConflict'
                      : saveFailed
                        ? 'workflow.saveFailed'
                        : (draftIssue ?? 'workflow.invalid')
                  )
                }}
              </span>
              <NButton v-if="remoteConflict" size="tiny" @click="alertDismissed = true">
                {{ $t('workflow.keepLocal') }}
              </NButton>
              <NButton v-if="saveFailed || remoteConflict" size="tiny" @click="guard() && load()">
                {{ $t('workflow.reload') }}
              </NButton>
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
                <Icon icon="mdi:chevron-double-down" />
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
                    <Icon icon="mdi:chevron-double-up" />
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
            :canvas-ids="[...contexts.keys()]"
            @locate="locateFailure"
            @snapshot="applyRunSnapshot"
            @copy="copyPath"
            @preview="openMediaPreview"
          />
        </div>
      </div>
      <NDrawer
        :show="Boolean(selected)"
        :width="410"
        :to="workspaceEl"
        :show-mask="false"
        :mask-closable="false"
        :block-scroll="false"
        :auto-focus="false"
        @update:show="
          v => {
            if (!v) selectedId = '';
          }
        "
      >
        <NDrawerContent v-if="selected" closable>
          <template #header>
            <div class="drawer-title">
              <div class="drawer-title-row">
                <span class="drawer-title-text" :title="drawerTitle">{{ drawerTitle }}</span>
                <span class="drawer-type-badge">{{ drawerTypeBadge }}</span>
                <NodeMetaEditor
                  v-if="editable"
                  ref="metaEditor"
                  :node-id="selectedId"
                  :name="selected.name ?? ''"
                  :description="selected.description ?? ''"
                  :fallback="labels.get(selectedId) ?? selected.type"
                  @update:name="v => updateText(selectedId, 'name', v)"
                  @update:description="v => updateText(selectedId, 'description', v)"
                />
              </div>
              <p v-if="selected.description?.trim()" class="drawer-description">{{ selected.description }}</p>
            </div>
          </template>
          <NAlert v-if="spec?.recommendation" type="info" class="my-3">
            {{ $t(spec.recommendation) }}
          </NAlert>
          <IterationPanel
            v-if="selected.type === 'iteration'"
            :issue="loopIssues.get(selected.id)"
            :graph="graph"
            :node="selected"
            :catalog="catalog"
            :disabled="!editable"
            @change="updateConfig"
          />
          <component
            :is="renderers.panel(selected.type)"
            v-else-if="!terminal(selected.type)"
            :key="selected.id"
            :schema="configSchema"
            :mapping-sources="selected.type === 'script' ? sourceTree : undefined"
            :sources="
              configTemplates || ['end', 'branch', 'aggregate', 'iteration.set_variable'].includes(selected.type)
                ? sourceTree
                : undefined
            "
            v-bind="
              configTemplates
                ? { templateKeys: configTemplates, display: templateDisplay, templateSample }
                : ['branch', 'aggregate', 'iteration.set_variable'].includes(selected.type)
                  ? {
                      graph: selectedContext!.graph,
                      nodeId: selected.id,
                      ...(selected.type === 'branch' && {
                        canvasId: selectedId,
                        dropTarget: bindDrag?.target?.nodeId === selectedId ? bindDrag.target : null
                      })
                    }
                  : {}
            "
            :catalog="
              ['trigger.action_event', 'branch', 'aggregate', 'agent', 'script'].includes(selected.type) ? catalog : undefined
            "
            :value="selected.config"
            :disabled="!editable"
            @change="updateConfig"
          />
          <NButton
            v-if="
              selected.type !== 'iteration' &&
              !selectedContext?.parent &&
              graph.nodes.some(node => node.type === 'iteration' && bindingSources(graph, selected!.id).has(node.id))
            "
            class="mb-3"
            :disabled="!editable"
            @click="openLoopComposer(selected.id)"
          >
            {{ $t('workflow.iterationChooseBodyOutput') }}
          </NButton>
          <SchemaForm
            v-if="selected.type !== 'trigger.manual' && spec?.input?.properties"
            :key="'arguments:' + selectedId"
            :schema="spec.input"
            :value="isObject(selected.config.arguments) ? selected.config.arguments : {}"
            :mapping="isObject(selected.config.mapping) ? selected.config.mapping : {}"
            :sources="sourceTree"
            :disabled="!editable"
            :node-id="selectedId"
            :bindings="drawerBindings"
            :display="templateDisplay"
            :template-sample="templateSample"
            :drag-active="Boolean(bindDrag)"
            :drop-target="bindDrag?.target?.nodeId === selectedId ? bindDrag.target : null"
            :no-append="!argumentTemplateNode(selected.type)"
            @change="v => updateConfig({ ...selected!.config, arguments: v })"
            @to-template="convertBinding"
            @bind="(key, path) => applyBinding(path, { nodeId: selectedId, key })"
            @convert="(key, path) => applyBinding(path, { nodeId: selectedId, key }, 'workflow.autoBindSuccess')"
            @unbind="key => unbind(selectedId, key)"
          />
          <AgentOptions
            v-if="selected.type === 'agent' && selected.config.mode === 'custom'"
            :value="selected.config"
            :catalog="catalog.agent"
            :disabled="!editable"
            @change="updateConfig"
          />
          <OutputSchemaTree :schema="spec?.output" :node-id="selected.id" @copy="copyPath" />
        </NDrawerContent>
      </NDrawer>
      <NModal
        :show="Boolean(loopComposer)"
        preset="card"
        :title="$t('workflow.iterationChooseBodyOutput')"
        style="width: min(560px, 90vw)"
        @update:show="
          value => {
            if (!value) loopComposer = null;
          }
        "
      >
        <div class="space-y-3">
          <SourceSelect
            :value="loopChoice"
            :options="loopPickerOptions"
            :placeholder="$t('workflow.iterationChooseBodyOutput')"
            @update:value="chooseLoopSource($event)"
          />
          <NInput v-model:value="loopField" :placeholder="$t('workflow.iterationOutputName')" />
          <AppSelect
            v-model:value="loopMode"
            :options="[
              { label: $t('workflow.iterationCollect'), value: 'collect' },
              {
                label: $t('workflow.iterationFlatten'),
                value: 'flatten',
                disabled: Boolean(loopSourceSchema?.type && loopSourceSchema.type !== 'array')
              },
              { label: $t('workflow.iterationFirst'), value: 'first_non_null' },
              { label: $t('workflow.iterationLast'), value: 'last_non_null' }
            ]"
          />
          <NInput
            v-if="loopComposer?.targetId"
            v-model:value="loopTargetField"
            :placeholder="$t('workflow.endFieldName')"
          />
          <p v-if="loopChoice" class="text-xs opacity-70">
            {{ loopField }} ← {{ loopChoice.split('/').slice(2).join('/') }} · {{ loopMode }} · {{ loopResultType }}
          </p>
          <div class="flex justify-end gap-2">
            <NButton @click="loopComposer = null">{{ $t('common.cancel') }}</NButton>
            <NButton
              type="primary"
              :disabled="
                !loopChoice ||
                !loopField.trim() ||
                Boolean(loopComposer?.targetId && !loopTargetField.trim()) ||
                Boolean(loopMode === 'flatten' && loopSourceSchema?.type && loopSourceSchema.type !== 'array')
              "
              @click="saveLoopBinding"
            >
              {{ $t('common.confirm') }}
            </NButton>
          </div>
        </div>
      </NModal>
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
          :children="childRuns"
          :active-run="activeRun"
          :debug-disabled="nodeDebugDisabled"
          @locate="
            id => {
              inspectorOpen = false;
              locateFailure(id);
            }
          "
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
h2.renamable {
  cursor: pointer;

  &:hover {
    text-decoration: underline dashed;
    text-underline-offset: 4px;
  }
}
.rename-input {
  min-width: 160px;
  max-width: 320px;
  padding: 0 4px;
  font-size: 16px;
  font-weight: 600;
  color: inherit;
  background: transparent;
  border: 1px solid currentColor;
  border-radius: 4px;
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
.drawer-title {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.drawer-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.drawer-title-text {
  overflow: hidden;
  font-size: 16px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.drawer-type-badge {
  flex-shrink: 0;
  padding: 1px 8px;
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.14);
  font-size: 11px;
  line-height: 18px;
  opacity: 0.75;
}
.drawer-title-row :deep(.meta-edit) {
  flex-shrink: 0;
  margin-left: auto;
}
.drawer-description {
  margin: 0;
  font-size: 12px;
  line-height: 1.6;
  color: rgb(var(--base-text-color) / 65%);
  white-space: pre-wrap;
  word-break: break-word;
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
  left: var(--wf-edge-gap);
  z-index: 6;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  padding: 0;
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
  left: var(--wf-edge-gap);
  z-index: 6;
  display: flex;
  flex-direction: column;
  width: 240px;
  max-height: calc(100% - var(--wf-edge-gap) - 100px);
  overflow: hidden;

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
.canvas-media-error {
  position: absolute;
  top: var(--wf-edge-gap);
  left: 50%;
  transform: translateX(-50%);
  z-index: 7;
  width: min(540px, calc(100% - 140px));
  background: var(--wf-surface);
  box-shadow: 0 3px 16px #18294324;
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
  transform-origin: top left;
  transition:
    opacity var(--wf-duration) ease,
    transform var(--wf-duration) ease;
}
.wf-panel-enter-from,
.wf-panel-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}
@media (prefers-reduced-motion: reduce) {
  .wf-panel-enter-active,
  .wf-panel-leave-active {
    transition: none;
  }
}
.header-extra {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
}
.loop-progress {
  padding: 0 6px;
  border-radius: 999px;
  background: rgba(137, 147, 165, 0.16);
  font-size: 10px;
  font-weight: 400;
  line-height: 16px;
  white-space: nowrap;
}
.loop-warning {
  display: flex;
  align-items: center;
  padding: 0;
  border: none;
  background: transparent;
  color: rgb(var(--warning-color));
  font-size: 14px;
  cursor: pointer;
}
.loop-empty {
  position: absolute;
  top: v-bind(loopBodyTop);
  right: 12px;
  bottom: 12px;
  left: 12px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  border: 1px dashed rgba(137, 147, 165, 0.5);
  border-radius: 8px;
  font-size: 11px;
  line-height: 16px;
  opacity: 0.65;
  pointer-events: none;
}
</style>
