import type { Graph } from './graph';
import { isObject, migrateBranch, validConnection, writeJson } from './graph';

/** Executable topology in addition to the editor's field/schema validation. */
export function draftTopologyValid(graph: Graph): boolean {
  const triggers = graph.nodes.filter(n => ['trigger.manual', 'trigger.action_event'].includes(n.type));
  if (triggers.length !== 1) return false;
  return connectedDag(graph, triggers[0].id);
}

export function connectedDag(graph: Graph, entry: string): boolean {
  const nodes = new Map(graph.nodes.map(n => [n.id, n]));
  if (nodes.size !== graph.nodes.length) return false;
  const edges = new Map<string, string[]>();
  for (const edge of graph.edges) {
    if (!validConnection(graph.nodes, graph.edges, edge, undefined, true)) return false;
    edges.set(edge.source, [...(edges.get(edge.source) ?? []), edge.target]);
  }
  if (
    graph.nodes.some(node => node.type === 'branch' && graph.edges.filter(edge => edge.source === node.id).length !== 2)
  )
    return false;
  const seen = new Set<string>(),
    visiting = new Set<string>();
  function visit(id: string): boolean {
    if (visiting.has(id)) return false;
    if (seen.has(id)) return true;
    visiting.add(id);
    if (!(edges.get(id) ?? []).every(visit)) return false;
    visiting.delete(id);
    seen.add(id);
    return true;
  }
  return visit(entry) && seen.size === nodes.size;
}

/** Compare JSON graph content regardless of object key order; retain big integers. */
export function sameRunGraph(left: Graph, right: Graph): boolean {
  function ordered(value: unknown): unknown {
    if (Array.isArray(value)) return value.map(ordered);
    if (isObject(value))
      return Object.fromEntries(
        Object.keys(value)
          .sort()
          .map(key => [key, ordered(value[key])])
      );
    return value;
  }
  function comparable(graph: Graph) {
    return ordered({
      ...graph,
      nodes: graph.nodes.map(node => (node.type === 'branch' ? { ...node, config: migrateBranch(node.config) } : node))
    });
  }
  return writeJson(comparable(left)) === writeJson(comparable(right));
}
