import { mediaNodeKind } from '@/utils/workflow/media';
import { editableRules } from '@/utils/workflow/branch';
import { isObject, bindingSources, validConnection } from '@/utils/workflow/graph';
import type { Graph, GraphEdge, Values } from '@/utils/workflow/graph';
import type { Catalog } from '@/service/api/workflows';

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

export function bindPlan(graph: Graph, path: string, target: BindTarget, catalog?: Catalog): BindPlan {
  const to = graph.nodes.find(n => n.id === target.nodeId);
  if (!to) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (to.type.startsWith('trigger.')) return { ok: false, reason: 'workflow.bindTriggerTarget' };
  let bound: Extract<BindPlan, { ok: true }>;
  if (to.type === 'iteration') {
    if (target.key !== 'input') return { ok: false, reason: 'workflow.bindTargetUnsupported' };
    bound = { ok: true, config: { ...to.config, input: path } };
  } else if (to.type === 'branch') {
    const rules = editableRules(to.config);
    const row = /^left:(\d+)$/.exec(target.key);
    if (!row || !rules[Number(row[1])]) return { ok: false, reason: 'workflow.bindTargetUnsupported' };
    rules[Number(row[1])] = { ...rules[Number(row[1])], left: path };
    bound = { ok: true, config: { match: to.config.match ?? 'all', rules } };
  } else {
    const model = to.type === 'agent' || Boolean(mediaNodeKind(to.type));
    const extensionInput = catalog?.node_types.find(n => n.id === to.type)?.input_schema;
    if (to.type !== 'action' && to.type !== 'connector.call' && !model && !extensionInput)
      return { ok: false, reason: 'workflow.bindTargetUnsupported' };
    bound = { ok: true, mapping: { ...(isObject(to.config.mapping) ? to.config.mapping : {}), [target.key]: path } };
  }
  if (graph.itemSchema && (path === '$item' || path.startsWith('$item/') || path === '$index')) return bound;
  if (!graph.itemSchema && (path === '$input' || path.startsWith('$input/'))) return bound;
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return { ok: false, reason: 'workflow.bindingPathInvalid' };
  const sourceId = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const from = graph.nodes.find(n => n.id === sourceId);
  if (!from) return { ok: false, reason: 'workflow.bindingNodeMissing' };
  if (from.id === to.id) return { ok: false, reason: 'workflow.bindSelf' };
  if (from.type === 'end') return { ok: false, reason: 'workflow.bindEndSource' };
  if (bindingSources(graph, to.id).has(from.id)) return bound;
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

export function edgeDependents(graph: Graph, remainingEdges: GraphEdge[]) {
  const remaining = { ...graph, edges: remainingEdges };
  return graph.nodes.flatMap(node => {
    const entries = Object.entries(isObject(node.config.mapping) ? node.config.mapping : {});
    const args = node.config.arguments;
    if (
      (node.type === 'agent' || Boolean(mediaNodeKind(node.type))) &&
      isObject(args) &&
      Array.isArray(args.references)
    ) {
      args.references.forEach((item, index) => {
        if (isObject(item) && typeof item.path === 'string') entries.push([`references[${index}]`, item.path]);
      });
    }
    const before = bindingSources(graph, node.id);
    const after = bindingSources(remaining, node.id);
    return entries.flatMap(([key, path]) => {
      if (typeof path !== 'string') return [];
      const [root, encoded] = path.split('/');
      if (root !== '$nodes' || !encoded) return [];
      const source = encoded.replaceAll('~1', '/').replaceAll('~0', '~');
      return before.has(source) && !after.has(source) ? [{ nodeId: node.id, key, path }] : [];
    });
  });
}
