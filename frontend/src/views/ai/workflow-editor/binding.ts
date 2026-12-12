import type { Catalog } from '@/service/api/workflows';
import { isObject, validConnection } from '@/utils/workflow/graph';
import type { Graph, GraphEdge, Values } from '@/utils/workflow/graph';
import { bindingLabel, nodePath } from './card-fields';
import { upstream } from './catalog';

export interface BindTarget {
  nodeId: string;
  key: string;
}
export type BindFailure =
  | 'workflow.bindingNodeMissing'
  | 'workflow.bindTriggerTarget'
  | 'workflow.bindTargetUnsupported'
  | 'workflow.bindingPathInvalid'
  | 'workflow.bindSelf'
  | 'workflow.bindEndSource'
  | 'workflow.bindBranchAmbiguous'
  | 'workflow.invalidEdge';
export type BindPlan = { ok: true; mapping: Values; edge?: GraphEdge } | { ok: false; reason: BindFailure };

export function bindPlan(graph: Graph, path: string, target: BindTarget): BindPlan {
  const to = graph.nodes.find(n => n.id === target.nodeId);
  if (!to) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (to.type.startsWith('trigger.')) return { ok: false, reason: 'workflow.bindTriggerTarget' };
  if (to.type !== 'action' && to.type !== 'connector.call')
    return { ok: false, reason: 'workflow.bindTargetUnsupported' };
  const mapping = { ...(isObject(to.config.mapping) ? to.config.mapping : {}), [target.key]: path };
  if (path === '$input' || path.startsWith('$input/')) return { ok: true, mapping };
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return { ok: false, reason: 'workflow.bindingPathInvalid' };
  const sourceId = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const from = graph.nodes.find(n => n.id === sourceId);
  if (!from) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (from.id === to.id) return { ok: false, reason: 'workflow.bindSelf' };
  if (from.type === 'end') return { ok: false, reason: 'workflow.bindEndSource' };
  if (graph.edges.some(e => e.source === from.id && e.target === to.id)) return { ok: true, mapping };
  if (from.type === 'branch') return { ok: false, reason: 'workflow.bindBranchAmbiguous' };
  const edge: GraphEdge = { source: from.id, target: to.id, source_handle: 'default' };
  if (!validConnection(graph.nodes, graph.edges, edge, 'input')) return { ok: false, reason: 'workflow.invalidEdge' };
  return { ok: true, mapping, edge };
}

export function unbindPlan(mapping: Values, key: string): Values {
  const next = { ...mapping };
  Reflect.deleteProperty(next, key);
  return next;
}

export function edgeDependents(graph: Graph, edge: GraphEdge) {
  const node = graph.nodes.find(n => n.id === edge.target);
  if (!node || !isObject(node.config.mapping)) return [];
  const base = nodePath(edge.source);
  return Object.entries(node.config.mapping)
    .filter(
      (entry): entry is [string, string] =>
        typeof entry[1] === 'string' && (entry[1] === base || entry[1].startsWith(base + '/'))
    )
    .map(([key, path]) => ({ nodeId: node.id, key, path }));
}

export interface PickerOption {
  key: string;
  label: string;
  children?: PickerOption[];
}
export function pickerTree(graph: Graph, catalog: Catalog, nodeId: string): PickerOption[] {
  const options = new Map<string, PickerOption>();
  const roots: PickerOption[] = [];
  for (const item of upstream(graph, nodeId, catalog)) {
    const option: PickerOption = { key: item.value, label: bindingLabel(graph, catalog, item.value) };
    options.set(option.key, option);
    const parent = options.get(option.key.slice(0, option.key.lastIndexOf('/')));
    if (parent) (parent.children ??= []).push(option);
    else roots.push(option);
  }
  return roots;
}
