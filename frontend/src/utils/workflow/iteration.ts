import type { CanvasNode, Graph, GraphNode, Values } from './graph';
import { isObject } from './graph';

export const entryHandle = 'body-entry';
export const bodyHeaderHeight = 160;
export const bodyInset = { x: 56, y: bodyHeaderHeight };

export function bodyOf(config: Values): Graph {
  const graph = isObject(config.graph) ? config.graph : {};
  return {
    schema_version: 1,
    nodes: Array.isArray(graph.nodes) ? graph.nodes : [],
    edges: Array.isArray(graph.edges) ? graph.edges : []
  };
}

export function terminal(kind: string) {
  return kind === 'iteration.break' || kind === 'iteration.continue';
}

export function placementIssue(kind: string, inside: boolean) {
  if (!inside && terminal(kind)) return 'workflow.iterationTerminalOnly';
  if (inside && kind === 'iteration') return 'workflow.iterationNested';
  if (inside && (kind.startsWith('trigger.') || kind === 'end')) return 'workflow.iterationPlacement';
}

export function entryNode(body: Graph) {
  const targets = new Set(body.edges.map(edge => edge.target));
  const roots = body.nodes.filter(node => !targets.has(node.id));
  return roots.length === 1 ? roots[0] : undefined;
}

export function bodyCanvasId(parent: string, local: string) {
  return '@body/' + encodeURIComponent(parent) + '/' + encodeURIComponent(local);
}

export function containerSize(children: CanvasNode[]) {
  return children.reduce(
    (size, child) => ({
      width: Math.max(size.width, child.position.x + (child.measured?.width ?? 280) + 48),
      height: Math.max(size.height, child.position.y + (child.measured?.height ?? 160) + 48)
    }),
    { width: 360, height: 220 }
  );
}

export function containerAt(nodes: CanvasNode[], point: { x: number; y: number }, exclude?: string) {
  return nodes.findLast(node => {
    if (node.id === exclude || node.data.kind !== 'iteration') return false;
    const size = containerSize(nodes.filter(child => child.parentId === node.id));
    const x = point.x - node.position.x,
      y = point.y - node.position.y;
    return x >= 0 && y >= 0 && x <= size.width && y <= size.height;
  });
}

export function withinBody(position: GraphNode['position']) {
  return { x: Math.max(bodyInset.x, position.x), y: Math.max(bodyInset.y, position.y) };
}

function rewritePath(path: string, ids: Map<string, string>) {
  return path.replace(/^\$nodes\/([^/]+)/, (prefix, encoded: string) => {
    const id = ids.get(encoded.replaceAll('~1', '/').replaceAll('~0', '~'));
    return id ? '$nodes/' + id : prefix;
  });
}

// Only rewrite binding positions. Literal arguments and script source are user data.
function remapConfig(node: GraphNode, ids: Map<string, string>) {
  const config = node.config;
  if (isObject(config.mapping))
    for (const [key, path] of Object.entries(config.mapping))
      if (typeof path === 'string') config.mapping[key] = rewritePath(path, ids);
  if (node.type === 'aggregate' && Array.isArray(config.groups)) {
    for (const group of config.groups) {
      if (isObject(group) && Array.isArray(group.sources))
        group.sources = group.sources.map(path => (typeof path === 'string' ? rewritePath(path, ids) : path));
    }
  }
  if (node.type === 'branch') {
    if (typeof config.condition === 'string') config.condition = rewritePath(config.condition, ids);
    for (const rule of Array.isArray(config.rules) ? config.rules : []) {
      if (typeof rule.left === 'string') rule.left = rewritePath(rule.left, ids);
      if (isObject(rule.right) && typeof rule.right.path === 'string')
        rule.right.path = rewritePath(rule.right.path, ids);
    }
  }
  if (node.type === 'http') {
    function templates(value: unknown): unknown {
      if (typeof value === 'string')
        return value.replace(/\$\{(\$nodes\/[^{}]+)\}/g, (_, path) => '${' + rewritePath(path, ids) + '}');
      if (Array.isArray(value)) return value.map(templates);
      if (isObject(value)) return Object.fromEntries(Object.entries(value).map(([key, val]) => [key, templates(val)]));
      return value;
    }
    for (const key of ['url', 'headers', 'query', 'body']) if (key in config) config[key] = templates(config[key]);
  }
}

export function remapIterationCopy(config: Values) {
  if (typeof config.input === 'string' && config.input.startsWith('$nodes/')) config.input = '';
  const body = bodyOf(config);
  const ids = new Map(body.nodes.map(node => [node.id, 'n-' + crypto.randomUUID()]));
  for (const node of body.nodes) {
    node.id = ids.get(node.id)!;
    remapConfig(node, ids);
  }
  for (const edge of body.edges) {
    edge.source = ids.get(edge.source) ?? edge.source;
    edge.target = ids.get(edge.target) ?? edge.target;
  }
  if (isObject(config.output))
    for (const [key, path] of Object.entries(config.output))
      if (typeof path === 'string') config.output[key] = rewritePath(path, ids);
}
