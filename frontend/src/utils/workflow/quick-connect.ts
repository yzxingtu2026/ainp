import { validConnection } from './graph';
import type { Graph, GraphEdge, GraphNode } from './graph';
import { bodyOf, entryHandle, placementIssue } from './iteration';

export interface QuickHandle {
  nodeId: string;
  handle: string;
  type: 'source' | 'target';
}

export const quickNodeOffset = 240;

export function quickConnectEdge(
  graph: Graph,
  handle: QuickHandle,
  kind: string,
  newId: string,
  entryTaken = false
): GraphEdge | null {
  const anchor = graph.nodes.find(node => node.id === handle.nodeId);
  if (!anchor || newId === handle.nodeId) return null;
  if (handle.handle === entryHandle) {
    if (handle.type !== 'source' || anchor.type !== 'iteration' || entryTaken || placementIssue(kind, true))
      return null;
    const body = bodyOf(anchor.config);
    if (body.nodes.some(node => node.id === newId) || body.edges.some(edge => edge.target === newId)) return null;
    return { source: handle.nodeId, target: newId, source_handle: entryHandle };
  }
  if (kind === 'end' && graph.nodes.some(node => node.type === 'end' && node.id !== newId)) return null;
  const candidate: GraphNode = { id: newId, type: kind, config: {}, position: { x: 0, y: 0 } };
  const nodes = graph.nodes.some(node => node.id === newId) ? graph.nodes : [...graph.nodes, candidate];
  const edge: GraphEdge =
    handle.type === 'source'
      ? { source: handle.nodeId, target: newId, source_handle: handle.handle }
      : { source: newId, target: handle.nodeId, ...(kind === 'branch' ? { source_handle: 'true' } : {}) };
  return validConnection(nodes, graph.edges, edge, 'input') ? edge : null;
}

export function quickConnectPoint(
  position: { x: number; y: number },
  type: 'source' | 'target',
  offset = quickNodeOffset
) {
  return { x: position.x + (type === 'source' ? offset : -offset), y: position.y };
}

export function offscreenCenter(
  rect: { x: number; y: number; width: number; height: number },
  viewport: { x: number; y: number; zoom: number },
  size: { width: number; height: number },
  margin = 24
) {
  const left = rect.x * viewport.zoom + viewport.x;
  const top = rect.y * viewport.zoom + viewport.y;
  const right = left + rect.width * viewport.zoom;
  const bottom = top + rect.height * viewport.zoom;
  if (left >= margin && top >= margin && right <= size.width - margin && bottom <= size.height - margin) return null;
  return { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
}
