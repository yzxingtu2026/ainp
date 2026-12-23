import { mediaNodeKind } from './media';
import { rewriteTemplateSources } from './template';
import { bodyCanvasId, bodyInset, bodyOf, entryHandle, entryNode, remapIterationCopy, terminal } from './iteration';
import { parse, stringify } from 'lossless-json';
import type { Edge, Node } from '@xyflow/vue';

export type Values = Record<string, unknown>;
export interface GenerationMode {
  title: string;
  min_images: number;
  max_images: number;
  roles?: string[];
  ratio?: string;
}
export interface Schema {
  generation?: {
    imageSizes?: import('@/service/api/workflows').ImageSizing[];
    labels?: string[];
    dynamic?: boolean;
    alias?: boolean;
    advanced?: boolean;
    allowTemplate?: boolean;
    conflict?: boolean;
    modes?: GenerationMode[];
    bindList?: boolean;
    agentImages?: number;
    roles?: string[];
  };
  default?: unknown;
  title?: string;
  description?: string;
  type?: string;
  enum?: unknown[];
  required?: string[];
  additionalProperties?: boolean;
  properties?: Record<string, Schema>;
  items?: Schema;
  minLength?: number;
  maxLength?: number;
  minimum?: number;
  maximum?: number;
  minItems?: number;
  maxItems?: number;
  /** 前端派生 schema 的媒体标记：值为附件 ID 的字段按图片/视频缩略渲染。 */
  'x-ainp-media'?: MediaKind;
  /** 素材字段单附件字节上限（仅声明，服务端按真实附件校验）。 */
  'x-ainp-max-bytes'?: number;
  /** 智能输入显式多行模式：保留换行/空行/缩进，提供放大编辑与字数提示。 */
  'x-ainp-multiline'?: boolean;
  'x-ainp-doc-link'?: { label: string; url: string }[];
  'x-ainp-enum-labels'?: string[];
  'x-ainp-task-data'?: boolean;
}
export type MediaKind = 'image' | 'video' | 'audio' | 'file';
export interface GraphNode {
  name?: string;
  description?: string;
  id: string;
  type: string;
  config: Values;
  position: { x: number; y: number };
}
export interface GraphEdge {
  source: string;
  target: string;
  source_handle?: string;
}
export interface Graph {
  /** Editor-only scope for binding helpers. */
  itemSchema?: Schema;
  variables?: Record<string, Schema>;
  sandbox?: { nodes: string[]; actions: string[] };
  schema_version: number;
  nodes: GraphNode[];
  edges: GraphEdge[];
}
export type CanvasNode = Node<
  { kind: string; localId?: string; bodyOffset?: GraphNode['position']; config: Values } & Pick<
    GraphNode,
    'name' | 'description'
  >
>;

export function readJson(raw: string): unknown {
  return parse(raw, undefined, token => {
    const n = Number(token);
    return /^-?\d+$/.test(token) && !Number.isSafeInteger(n) ? BigInt(token) : n;
  });
}
export function writeJson(value: unknown, pretty = false) {
  return stringify(value, undefined, pretty ? 2 : undefined) ?? '';
}
export function isObject(value: unknown): value is Values {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}
export function fields(schema?: Schema | null) {
  return Object.entries(schema?.properties ?? {}).map(([key, spec]) => ({
    key,
    spec,
    label: spec.title || key,
    help: spec.description,
    required: schema?.required?.includes(key) ?? false
  }));
}
export function matches(spec: Schema, value: unknown): boolean {
  if (spec.enum && !spec.enum.includes(value)) return false;
  if (spec['x-ainp-media']) return mediaValueMatches(spec, value);
  switch (spec.type) {
    case 'number':
    case 'integer':
      return (
        (typeof value === 'bigint' ||
          (typeof value === 'number' &&
            Number.isFinite(value) &&
            (spec.type !== 'integer' || Number.isInteger(value)))) &&
        (spec.minimum === undefined || value >= spec.minimum) &&
        (spec.maximum === undefined || value <= spec.maximum)
      );
    case 'string':
      return (
        typeof value === 'string' &&
        (spec.minLength === undefined || [...value].length >= spec.minLength) &&
        (spec.maxLength === undefined || [...value].length <= spec.maxLength)
      );
    case 'boolean':
      return typeof value === 'boolean';
    case 'array':
      return (
        Array.isArray(value) &&
        (spec.minItems === undefined || value.length >= spec.minItems) &&
        (spec.maxItems === undefined || value.length <= spec.maxItems) &&
        value.every(item => !spec.items || matches(spec.items, item))
      );
    case 'object':
      return (
        isObject(value) &&
        (spec.additionalProperties !== false ||
          Object.keys(value).every(key => Object.hasOwn(spec.properties ?? {}, key))) &&
        (spec.required ?? []).every(k => Object.hasOwn(value, k)) &&
        fields(spec).every(f => !Object.hasOwn(value, f.key) || matches(f.spec, value[f.key]))
      );
    default:
      return true;
  }
}
const uuid = /^[a-f\d]{8}(?:-[a-f\d]{4}){3}-[a-f\d]{12}$/i;
const sha256 = /^[a-f\d]{64}$/;

/** Durable MediaRef identity check shared by input matching and the picker. */
export function isMediaRef(value: unknown, kind: MediaKind): boolean {
  if (!isObject(value)) return false;
  if (!Object.keys(value).every(key => ['attachment_id', 'revision', 'media_type', 'mime'].includes(key))) return false;
  if (typeof value.attachment_id !== 'string' || !uuid.test(value.attachment_id)) return false;
  if (typeof value.revision !== 'string' || !sha256.test(value.revision)) return false;
  if (value.media_type !== kind) return false;
  if (value.mime !== undefined) {
    if (typeof value.mime !== 'string' || !value.mime) return false;
    if (kind === 'image' && !/^image\/(jpeg|png|gif|webp)$/.test(value.mime)) return false;
    if (kind === 'video' && !value.mime.startsWith('video/')) return false;
    if (kind === 'audio' && !value.mime.startsWith('audio/')) return false;
  }
  return true;
}

function mediaValueMatches(spec: Schema, value: unknown): boolean {
  const kind = spec['x-ainp-media'] as MediaKind;
  if (spec.type === 'array') {
    return (
      Array.isArray(value) &&
      (spec.minItems === undefined || value.length >= spec.minItems) &&
      (spec.maxItems === undefined || value.length <= spec.maxItems) &&
      value.every(item => isMediaRef(item, kind))
    );
  }
  return isMediaRef(value, kind);
}
const normalize = (key: string) =>
  key
    .replaceAll('-', '_')
    .replace(/([a-z0-9])([A-Z])/g, '$1_$2')
    .toLowerCase();

function referencePath(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    (value === '$input' ||
      value.startsWith('$input/') ||
      value.startsWith('$nodes/') ||
      value === '$item' ||
      value.startsWith('$item/') ||
      value === '$index')
  );
}
function portableEntry(parent: Values, raw: string, child: unknown): boolean {
  const key = normalize(raw);
  if (['action_id', 'agent_code', 'credential_name'].includes(key)) {
    if (typeof child !== 'string' || !/^[a-z][a-z\d_.-]{0,127}$/i.test(child) || uuid.test(child)) return false;
    if (
      key === 'agent_code' &&
      !Object.entries(parent).some(
        ([k, v]) =>
          ['agent_version', 'version'].includes(normalize(k)) &&
          ((typeof v === 'number' && v > 0) || (typeof v === 'string' && Boolean(v.trim())))
      )
    )
      return false;
  } else if (
    /(^|_)(ids?|token)$/.test(key) ||
    /credential|password|passwd|secret|apikey|accesskey|privatekey|authorization/.test(key.replaceAll('_', ''))
  )
    return false;
  return portable(child);
}
export function portable(value: unknown): boolean {
  if (typeof value === 'string')
    return !uuid.test(value) && !/[a-z][a-z\d+.-]*:\/\//i.test(value) && !value.startsWith('//');
  if (Array.isArray(value)) return value.every(portable);
  if (!isObject(value)) return true;
  return Object.entries(value).every(([raw, child]) => {
    if (normalize(raw) === 'mapping' && isObject(child))
      return Object.entries(child).every(([name, path]) => referencePath(path) || portableEntry(child, name, path));
    return portableEntry(value, raw, child);
  });
}
/** Mirrors the backend probe for literal page URLs in action-bound arguments. */
export function urlArgumentAcceptable(raw: string): boolean {
  const probe = raw.replace(/\$\{[^{}]+\}/g, 'value');
  const sole = /^\$\{[^{}]+\}$/.test(raw.trim()) ? 'https://example.org' : probe;
  if (!sole.trim()) return true;
  try {
    const url = new URL(sole);
    return (
      (url.protocol === 'https:' || url.protocol === 'http:') && Boolean(url.hostname) && !url.username && !url.hash
    );
  } catch {
    return false;
  }
}
export function upstreamIds(graph: Graph, target: string): Set<string> {
  const incoming = new Map<string, string[]>();
  for (const edge of graph.edges) {
    const sources = incoming.get(edge.target) ?? [];
    sources.push(edge.source);
    incoming.set(edge.target, sources);
  }
  const ids = new Set<string>();
  const pending = [target];
  for (let i = 0; i < pending.length; i++) {
    for (const source of incoming.get(pending[i]) ?? []) {
      if (source === target || ids.has(source)) continue;
      ids.add(source);
      pending.push(source);
    }
  }
  return ids;
}

/** Body runs receive direct predecessor outputs. The main graph retains ancestor lookup. */
export function bindingSources(graph: Graph, target: string): Set<string> {
  if (graph.itemSchema || graph.nodes.some(n => n.id === target && n.type === 'iteration')) {
    return new Set(graph.edges.filter(e => e.target === target).map(e => e.source));
  }
  return upstreamIds(graph, target);
}
export function validConnection(
  nodes: GraphNode[],
  edges: GraphEdge[],
  edge: GraphEdge,
  targetHandle?: string | null,
  existing = false
) {
  const from = nodes.find(n => n.id === edge.source);
  const to = nodes.find(n => n.id === edge.target);
  if (
    !from ||
    !to ||
    from === to ||
    from.type === 'end' ||
    terminal(from.type) ||
    to.type.startsWith('trigger.') ||
    (targetHandle && targetHandle !== 'input')
  )
    return false;
  let rest = edges;
  if (existing) {
    const self = edges.findIndex(
      e =>
        e.source === edge.source && e.target === edge.target && (e.source_handle ?? '') === (edge.source_handle ?? '')
    );
    if (self >= 0) rest = edges.filter((_, index) => index !== self);
  }
  if (from.type === 'branch') {
    if (
      !['true', 'false'].includes(edge.source_handle ?? '') ||
      rest.some(e => e.source === from.id && (e.source_handle === edge.source_handle || e.target === to.id))
    )
      return false;
  } else if (edge.source_handle && edge.source_handle !== 'default') return false;
  return !rest.some(e => e.source === from.id && e.target === to.id);
}
export function migrateBranch(config: Values): Values {
  if (typeof config.condition === 'string' && Object.keys(config).length === 1)
    return { match: 'all', rules: [{ left: config.condition.replace(/^\$\{([^{}]+)\}$/, '$1'), operator: 'is_true' }] };
  return config;
}

export function toCanvas(graph: Graph) {
  if (graph.schema_version !== 1) throw new Error('schema_version');
  const nodes: CanvasNode[] = [];
  const edges: Edge[] = [];
  function append(part: Graph, parent?: string, offset = bodyInset) {
    const id = (local: string) => (parent ? bodyCanvasId(parent, local) : local);
    for (const n of part.nodes) {
      const position = { ...n.position };
      if (parent) {
        position.x = (position.x ?? 0) + offset.x;
        position.y = (position.y ?? 0) + offset.y;
      }
      const body = !parent && n.type === 'iteration' ? bodyOf(n.config) : undefined;
      const bodyOffset = body && {
        x: bodyInset.x - Math.min(0, ...body.nodes.map(child => child.position.x)),
        y: bodyInset.y - Math.min(0, ...body.nodes.map(child => child.position.y))
      };
      nodes.push({
        id: id(n.id),
        type: 'workflow',
        position,
        ...(parent ? { parentId: parent, extent: 'parent' as const } : {}),
        data: {
          kind: n.type,
          config: n.type === 'branch' ? migrateBranch(n.config) : n.config,
          name: n.name,
          description: n.description,
          ...(bodyOffset && { bodyOffset }),
          ...(parent && { localId: n.id })
        }
      });
      if (body) append(body, n.id, bodyOffset);
    }
    for (const edge of part.edges)
      edges.push({
        id: 'edge-' + edges.length,
        source: id(edge.source),
        target: id(edge.target),
        sourceHandle: edge.source_handle
      });
    const entry = parent && entryNode(part);
    if (parent && entry)
      edges.push({
        id: 'edge-' + edges.length,
        source: parent,
        sourceHandle: entryHandle,
        target: id(entry.id),
        targetHandle: 'input'
      });
  }
  append(graph);
  return { sandbox: graph.sandbox, nodes, edges };
}
export const nodeNameLimit = 80;
export const nodeDescriptionLimit = 500;

export function duplicateNode(source: CanvasNode, title: string, suffix: string): CanvasNode {
  const config = readJson(writeJson(source.data.config)) as Values;
  const isNodePath = (value: unknown) => typeof value === 'string' && value.startsWith('$nodes/');
  if (isObject(config.mapping)) {
    config.mapping = Object.fromEntries(Object.entries(config.mapping).filter(([, path]) => !isNodePath(path)));
  }
  if (
    (source.data.kind === 'agent' || Boolean(mediaNodeKind(source.data.kind))) &&
    isObject(config.arguments) &&
    Array.isArray(config.arguments.references)
  ) {
    const refs = config.arguments.references.filter(item => !isObject(item) || !isNodePath(item.path));
    if (refs.length) config.arguments.references = refs;
    else delete config.arguments.references;
  }
  rewriteTemplateSources(source.data.kind, config, () => '');
  if (source.data.kind === 'branch' && isNodePath(config.condition)) delete config.condition;
  if (source.data.kind === 'aggregate' && Array.isArray(config.groups)) {
    for (const group of config.groups) if (isObject(group)) group.sources = [];
  }
  if (source.data.kind === 'branch' && Array.isArray(config.rules)) {
    for (const rule of config.rules) {
      if (!isObject(rule)) continue;
      if (isNodePath(rule.left)) rule.left = '';
      if (isObject(rule.right) && isNodePath(rule.right.path)) rule.right = { path: '' };
    }
  }
  if (source.data.kind === 'iteration') remapIterationCopy(config);
  return {
    id: 'n-' + crypto.randomUUID(),
    type: 'workflow',
    position: { x: source.position.x + 32, y: source.position.y + 32 },
    data: { ...source.data, config, name: [...title].slice(0, nodeNameLimit - [...suffix].length).join('') + suffix },
    selected: true
  };
}
export function fromCanvas(nodes: CanvasNode[], edges: Edge[], sandbox?: Graph['sandbox']): Graph {
  const grantedNodes = sandbox?.nodes.filter(id => nodes.some(node => node.id === id));
  function serialize(parent?: string, offset = bodyInset): Pick<Graph, 'nodes' | 'edges'> {
    const members = nodes.filter(node => node.parentId === parent);
    const ids = new Map(members.map(node => [node.id, node.data.localId ?? node.id]));
    return {
      nodes: members.map(n => ({
        id: ids.get(n.id)!,
        type: n.data.kind,
        position: parent ? { x: n.position.x - offset.x, y: n.position.y - offset.y } : { ...n.position },
        config:
          !parent && n.data.kind === 'iteration'
            ? { ...n.data.config, graph: serialize(n.id, n.data.bodyOffset) }
            : n.data.config,
        ...(n.data.name && { name: n.data.name }),
        ...(n.data.description && { description: n.data.description })
      })),
      edges: edges
        .filter(e => ids.has(e.source) && ids.has(e.target))
        .map(e => ({
          source: ids.get(e.source)!,
          target: ids.get(e.target)!,
          ...(e.sourceHandle ? { source_handle: e.sourceHandle } : {})
        }))
    };
  }
  return {
    schema_version: 1,
    ...(sandbox && grantedNodes?.length ? { sandbox: { nodes: grantedNodes, actions: sandbox.actions } } : {}),
    ...serialize()
  };
}
export function history(first: string) {
  const stack = [first];
  let cursor = 0;
  return {
    record(snapshot: string) {
      if (stack[cursor] === snapshot) return;
      stack.splice(cursor + 1, Infinity, snapshot);
      if (stack.length > 80) stack.shift();
      cursor = stack.length - 1;
    },
    undo() {
      cursor = Math.max(0, cursor - 1);
      return stack[cursor];
    },
    redo() {
      cursor = Math.min(stack.length - 1, cursor + 1);
      return stack[cursor];
    },
    get canUndo() {
      return cursor > 0;
    },
    get canRedo() {
      return cursor < stack.length - 1;
    }
  };
}
export function byNode<T extends { node_id: string }>(records: T[]) {
  return Object.fromEntries(records.map(item => [item.node_id, item]));
}
