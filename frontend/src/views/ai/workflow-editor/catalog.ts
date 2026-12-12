import { validBranch } from '@/utils/workflow/branch';
import type { Capability, Catalog } from '@/service/api/workflows';
import { deriveEventOutput, scannableEventConfig, validEventConfig } from '@/utils/workflow/action-event';
import { isObject, matches, portable } from '@/utils/workflow/graph';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';

export function paletteActions(catalog: Catalog) {
  return catalog.actions.filter(action => action.workflow_candidate);
}

export function projectCapability(code: string, capability: Capability) {
  return { connector_code: code, capability: capability.name, fingerprint: capability.fingerprint };
}
const identityConfigKeys: Record<string, readonly string[]> = {
  action: ['action_id'],
  'connector.call': ['connector_code', 'capability', 'fingerprint'],
  agent: ['agent_code', 'agent_version']
};
export function panelConfigSchema(node: GraphNode, catalog: Catalog): Schema {
  const info = describe(node, catalog);
  const schema = info.type?.config_schema ?? {};
  const hidden = new Set(identityConfigKeys[node.type] ?? []);
  if (info.input?.properties) {
    hidden.add('arguments');
    hidden.add('mapping');
  }
  return {
    ...schema,
    properties: Object.fromEntries(Object.entries(schema.properties ?? {}).filter(([key]) => !hidden.has(key))),
    required: schema.required?.filter(key => !hidden.has(key))
  };
}
export function describe(node: GraphNode, catalog: Catalog) {
  const type = catalog.node_types.find(n => n.id === node.type);
  const action = node.type === 'action' ? catalog.actions.find(a => a.action_id === node.config.action_id) : undefined;
  const capability =
    node.type === 'connector.call' &&
    catalog.previews &&
    Object.hasOwn(catalog.previews, String(node.config.connector_code))
      ? catalog.previews?.[String(node.config.connector_code)]?.find(
          c => c.name === node.config.capability && c.fingerprint === node.config.fingerprint
        )
      : undefined;
  const modelInput = ['agent', 'image.generate', 'video.generate'].includes(node.type)
    ? type?.config_schema.properties?.arguments
    : undefined;
  return {
    type,
    capability,
    input:
      capability?.input_schema ??
      action?.input_schema ??
      (modelInput ? { ...modelInput, required: [node.type === 'agent' ? 'message' : 'prompt'] } : undefined),
    action,
    recommendation: action && !action.workflow_candidate ? ('workflow.actionNotRecommended' as const) : undefined,
    description:
      node.description?.trim() ||
      capability?.description?.trim() ||
      action?.description?.trim() ||
      type?.description?.trim() ||
      '',
    title: node.name?.trim() || capability?.name || action?.name || type?.title || node.type,
    output:
      node.type === 'trigger.action_event'
        ? deriveEventOutput(node.config, catalog)
        : (action?.output_schema ?? type?.output_schema)
  };
}
function validSource(graph: Graph, target: string, path: unknown) {
  if (typeof path !== 'string') return false;
  if (path === '$input' || path.startsWith('$input/')) return true;
  const [root, encoded] = path.split('/');
  if (root !== '$nodes' || !encoded) return false;
  const source = encoded.replaceAll('~1', '/').replaceAll('~0', '~');
  return graph.edges.some(e => e.target === target && e.source === source) && graph.nodes.some(n => n.id === source);
}

export type BindingIssue =
  | 'workflow.bindingPathInvalid'
  | 'workflow.bindingNodeMissing'
  | 'workflow.bindingEdgeMissing'
  | 'workflow.bindingFieldMissing'
  | 'workflow.bindingTypeMismatch';
export function arraySpec(schema?: Schema | null): boolean {
  if (!schema) return false;
  return schema.type ? schema.type === 'array' : Boolean(!schema.properties && schema.items);
}
export function bindingIssue(graph: Graph, catalog: Catalog, target: string, path: unknown): BindingIssue | undefined {
  if (typeof path !== 'string' || !path) return 'workflow.bindingPathInvalid';
  if (path === '$input' || path.startsWith('$input/')) return undefined;
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return 'workflow.bindingPathInvalid';
  const sourceId = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const source = graph.nodes.find(n => n.id === sourceId);
  if (!source) return 'workflow.bindingNodeMissing';
  if (!graph.edges.some(e => e.target === target && e.source === sourceId)) return 'workflow.bindingEdgeMissing';
  let schema = describe(source, catalog).output;
  for (const segment of segments.slice(2)) {
    if (arraySpec(schema)) {
      if (!/^\d+$/.test(segment)) return 'workflow.bindingPathInvalid';
      schema = schema?.items;
      continue;
    }
    const properties = schema?.properties;
    if (!properties) return undefined;
    const key = segment.replaceAll('~1', '/').replaceAll('~0', '~');
    const spec = properties[key];
    if (!spec) return 'workflow.bindingFieldMissing';
    schema = spec;
  }
  return undefined;
}

export function endDraftIssue(graph: Graph) {
  const ends = graph.nodes.filter(node => node.type === 'end');
  if (ends.length > 1) return 'workflow.endDuplicate';
  const end = ends[0];
  if (!end) return;
  if (Object.keys(end.config).some(key => key !== 'mapping')) return 'workflow.invalid';
  if (graph.edges.some(e => e.source === end.id)) return 'workflow.endOutgoing';
  if (!graph.edges.some(e => e.target === end.id)) return 'workflow.endIncoming';
  const mapping = end.config.mapping;
  if (
    mapping !== undefined &&
    (!isObject(mapping) || Object.entries(mapping).some(([key, path]) => !key || !validSource(graph, end.id, path)))
  ) {
    return 'workflow.endMappingInvalid';
  }
}

export function branchDraftIssue(graph: Graph, node: GraphNode) {
  if (node.type === 'branch' && !validBranch(node.config, path => validSource(graph, node.id, path)))
    return 'workflow.branchInvalid';
}

export function validDraft(graph: Graph, catalog: Catalog) {
  if (endDraftIssue(graph)) return false;
  const ids = new Set(graph.nodes.map(n => n.id));
  if (ids.size !== graph.nodes.length || graph.edges.some(e => !ids.has(e.source) || !ids.has(e.target))) return false;
  const end = graph.nodes.find(n => n.type === 'end');
  if (
    end &&
    isObject(end.config.mapping) &&
    Object.values(end.config.mapping).some(path => bindingIssue(graph, catalog, end.id, path))
  )
    return false;
  return graph.nodes.every(node => {
    const { type, input } = describe(node, catalog);
    const scanned = node.type === 'trigger.action_event' ? scannableEventConfig(node.config) : node.config;
    if (
      !type ||
      (node.type !== 'end' && node.type !== 'branch' && !portable(scanned)) ||
      !matches(type.config_schema, node.config)
    )
      return false;
    if (branchDraftIssue(graph, node)) return false;
    if (node.type === 'trigger.action_event' && !validEventConfig(node.config, catalog)) return false;
    const mapped = node.config.mapping;
    if (
      ['action', 'connector.call', 'script', 'agent', 'image.generate', 'video.generate'].includes(node.type) &&
      mapped !== undefined &&
      (!isObject(mapped) || !Object.values(mapped).every(path => !bindingIssue(graph, catalog, node.id, path)))
    )
      return false;
    if (!input) return true;
    const mapping = isObject(mapped) ? mapped : {};
    const args = isObject(node.config.arguments) ? node.config.arguments : {};
    const schema = {
      ...input,
      required: input.required?.filter(k => !Object.hasOwn(mapping, k))
    };
    return matches(schema, Object.fromEntries(Object.entries(args).filter(([k]) => !Object.hasOwn(mapping, k))));
  });
}
function childPaths(base: string, schema?: Schema | null): { label: string; value: string }[] {
  if (arraySpec(schema)) {
    const value = base + '/0';
    return [{ value, label: '[0] · ' + value }, ...childPaths(value, schema?.items)];
  }
  return Object.entries(schema?.properties ?? {}).flatMap(([key, spec]) => {
    const value = base + '/' + key.replaceAll('~', '~0').replaceAll('/', '~1');
    return [{ value, label: (spec.title || key) + ' · ' + value }, ...childPaths(value, spec)];
  });
}
export function upstream(graph: Graph, id: string, catalog: Catalog) {
  return [
    { value: '$input', label: '$input' },
    ...graph.edges
      .filter(e => e.target === id)
      .flatMap(e => {
        const node = graph.nodes.find(n => n.id === e.source);
        if (!node) return [];
        const base = '$nodes/' + node.id.replaceAll('~', '~0').replaceAll('/', '~1');
        return [{ value: base, label: base }, ...childPaths(base, describe(node, catalog).output)];
      })
  ];
}
