import type { Capability, Catalog } from '@/service/api/workflows';
import { deriveEventOutput, scannableEventConfig, validEventConfig } from '@/utils/workflow/action-event';
import { isObject, matches, portable } from '@/utils/workflow/graph';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';

export function projectCapability(code: string, capability: Capability) {
  return { connector_code: code, capability: capability.name, fingerprint: capability.fingerprint };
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
  return {
    type,
    capability,
    input: capability?.input_schema ?? action?.input_schema,
    action,
    title: capability?.name || action?.name || type?.title || node.type,
    output:
      node.type === 'trigger.action_event'
        ? deriveEventOutput(node.config, catalog)
        : (action?.output_schema ?? type?.output_schema)
  };
}
export function validDraft(graph: Graph, catalog: Catalog) {
  const ids = new Set(graph.nodes.map(n => n.id));
  if (ids.size !== graph.nodes.length || graph.edges.some(e => !ids.has(e.source) || !ids.has(e.target))) return false;
  return graph.nodes.every(node => {
    const { type, input } = describe(node, catalog);
    const scanned = node.type === 'trigger.action_event' ? scannableEventConfig(node.config) : node.config;
    if (!type || !portable(scanned) || !matches(type.config_schema, node.config)) return false;
    if (node.type === 'trigger.action_event' && !validEventConfig(node.config, catalog)) return false;
    const mapped = node.config.mapping;
    if (
      (node.type === 'action' || node.type === 'connector.call' || node.type === 'script') &&
      mapped !== undefined &&
      (!isObject(mapped) ||
        !Object.values(mapped).every(path => {
          if (typeof path !== 'string') return false;
          if (path === '$input' || path.startsWith('$input/')) return true;
          const [root, encoded] = path.split('/');
          if (root !== '$nodes' || !encoded) return false;
          const source = encoded.replaceAll('~1', '/').replaceAll('~0', '~');
          return graph.edges.some(e => e.target === node.id && e.source === source);
        }))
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
function paths(base: string, schema?: Schema | null): { label: string; value: string }[] {
  return Object.entries(schema?.properties ?? {}).flatMap(([key, spec]) => {
    const value = base + '/' + key.replaceAll('~', '~0').replaceAll('/', '~1');
    return [{ value, label: (spec.title || key) + ' · ' + value }, ...paths(value, spec)];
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
        return [{ value: base, label: base }, ...paths(base, describe(node, catalog).output)];
      })
  ];
}
