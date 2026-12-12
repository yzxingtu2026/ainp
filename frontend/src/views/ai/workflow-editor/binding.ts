import { editableRules } from '@/utils/workflow/branch';
import { isObject, validConnection } from '@/utils/workflow/graph';
import type { Graph, GraphEdge, Values } from '@/utils/workflow/graph';
import { nodePath } from './card-fields';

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
export type BindPlan =
  | { ok: true; mapping: Values; edge?: GraphEdge }
  | { ok: true; config: Values; edge?: GraphEdge }
  | { ok: false; reason: BindFailure };

export function bindPlan(graph: Graph, path: string, target: BindTarget): BindPlan {
  const to = graph.nodes.find(n => n.id === target.nodeId);
  if (!to) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (to.type.startsWith('trigger.')) return { ok: false, reason: 'workflow.bindTriggerTarget' };
  let bound: Extract<BindPlan, { ok: true }>;
  if (to.type === 'branch') {
    const rules = editableRules(to.config);
    const row = /^left:(\d+)$/.exec(target.key);
    if (!row || !rules[Number(row[1])]) return { ok: false, reason: 'workflow.bindTargetUnsupported' };
    rules[Number(row[1])] = { ...rules[Number(row[1])], left: path };
    bound = { ok: true, config: { match: to.config.match ?? 'all', rules } };
  } else {
    if (to.type !== 'action' && to.type !== 'connector.call')
      return { ok: false, reason: 'workflow.bindTargetUnsupported' };
    bound = { ok: true, mapping: { ...(isObject(to.config.mapping) ? to.config.mapping : {}), [target.key]: path } };
  }
  if (path === '$input' || path.startsWith('$input/')) return bound;
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return { ok: false, reason: 'workflow.bindingPathInvalid' };
  const sourceId = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const from = graph.nodes.find(n => n.id === sourceId);
  if (!from) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (from.id === to.id) return { ok: false, reason: 'workflow.bindSelf' };
  if (from.type === 'end') return { ok: false, reason: 'workflow.bindEndSource' };
  if (graph.edges.some(e => e.source === from.id && e.target === to.id)) return bound;
  if (from.type === 'branch') return { ok: false, reason: 'workflow.bindBranchAmbiguous' };
  const edge: GraphEdge = { source: from.id, target: to.id, source_handle: 'default' };
  if (!validConnection(graph.nodes, graph.edges, edge, 'input')) return { ok: false, reason: 'workflow.invalidEdge' };
  return { ...bound, edge };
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
