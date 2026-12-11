import type { Graph, Values } from './graph';
import type { NodeRunLatest } from '@/service/api/workflows';
import { isObject } from './graph';

export function debugParents(graph: Graph, nodeId: string) {
  const ids = new Set(graph.edges.filter(edge => edge.target === nodeId).map(edge => edge.source));
  return graph.nodes.filter(node => ids.has(node.id));
}
/** Select historical run input and successful upstream outputs for the editor. */
export function debugPrefill(
  target: NodeRunLatest | null | undefined,
  parents: (NodeRunLatest | null | undefined)[],
  ids: string[]
) {
  const input = isObject(target?.run_input)
    ? target.run_input
    : parents.find(row => isObject(row?.run_input))?.run_input;
  const upstream: Values = {};
  ids.forEach((id, index) => {
    const row = parents[index];
    if (row?.status === 'succeeded') upstream[id] = row.output_json;
  });
  return { input: isObject(input) ? input : {}, upstream, found: Boolean(target || parents.some(Boolean)) };
}
export function debugDuration(started?: string, finished?: string) {
  if (!started || !finished) return null;
  const duration = Date.parse(finished) - Date.parse(started);
  return Number.isFinite(duration) ? Math.max(0, duration) : null;
}
