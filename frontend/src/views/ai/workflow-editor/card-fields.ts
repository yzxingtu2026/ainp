import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';
import { fields, isObject } from '@/utils/workflow/graph';
import { bindingIssue, describe } from './catalog';
import type { BindingIssue } from './catalog';

export interface CardInputRow {
  key: string;
  label: string;
  required: boolean;
  preview?: string;
  badge?: string;
  bindable?: boolean;
  binding?: { path: string; label: string; issue?: BindingIssue };
}
export interface CardOutputRow {
  key: string;
  label: string;
  type: string;
  path: string;
  help?: string;
}

export const cardFieldLimit = 5;
const previewLimit = 24;

export function encodeSegment(value: string) {
  return value.replaceAll('~', '~0').replaceAll('/', '~1');
}
export function nodePath(id: string) {
  return '$nodes/' + encodeSegment(id);
}
export function fieldPath(id: string, key: string) {
  return nodePath(id) + '/' + encodeSegment(key);
}
export function schemaType(spec?: Schema | null): string {
  if (!spec) return 'any';
  if (spec.type) return spec.type === 'integer' ? 'number' : spec.type;
  if (spec.properties) return 'object';
  if (spec.items) return 'array';
  return 'any';
}
export function outputTypeIcon(type: string) {
  const icons: Record<string, string> = {
    string: 'mdi:format-text',
    number: 'mdi:numeric',
    boolean: 'mdi:toggle-switch-outline',
    object: 'mdi:code-json',
    array: 'mdi:code-brackets'
  };
  return icons[type] ?? 'mdi:arrow-right-bold-box-outline';
}
export function valuePreview(value: unknown): { preview?: string; badge?: string } {
  if (Array.isArray(value)) return { badge: '[…]' };
  if (isObject(value)) return { badge: '{…}' };
  if (value === null) return { preview: 'null' };
  const text = String(value);
  return { preview: [...text].length > previewLimit ? [...text].slice(0, previewLimit).join('') + '…' : text };
}
export function bindingLabel(graph: Graph, catalog: Catalog, path: string): string {
  if (path === '$input') return '$input';
  if (path.startsWith('$input/')) return '$input · ' + path.slice('$input/'.length);
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || segments.length < 2) return path;
  const id = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const source = graph.nodes.find(node => node.id === id);
  if (!source) return path;
  const info = describe(source, catalog);
  if (segments.length === 2) return info.title;
  let schema = info.output;
  const names: string[] = [];
  for (const segment of segments.slice(2)) {
    const key = segment.replaceAll('~1', '/').replaceAll('~0', '~');
    const spec = schema?.properties?.[key];
    names.push(spec?.title || key);
    schema = spec;
  }
  return info.title + ' · ' + names.join('.');
}
export function inputRows(node: GraphNode, catalog: Catalog, graph: Graph): CardInputRow[] {
  const info = describe(node, catalog);
  if (node.type === 'action' || node.type === 'connector.call') {
    if (!info.input) return [];
    const args = isObject(node.config.arguments) ? node.config.arguments : {};
    const mapping = isObject(node.config.mapping) ? node.config.mapping : {};
    return fields(info.input).map(field => {
      const path = mapping[field.key];
      if (typeof path === 'string' && path) {
        return {
          key: field.key,
          label: field.label,
          required: field.required,
          bindable: true,
          binding: {
            path,
            label: bindingLabel(graph, catalog, path),
            issue: bindingIssue(graph, catalog, node.id, path)
          }
        };
      }
      return {
        key: field.key,
        label: field.label,
        required: field.required,
        bindable: true,
        ...(Object.hasOwn(args, field.key) ? valuePreview(args[field.key]) : {})
      };
    });
  }
  return fields(info.type?.config_schema).map(field => ({
    key: field.key,
    label: field.label,
    required: field.required,
    ...(Object.hasOwn(node.config, field.key) ? valuePreview(node.config[field.key]) : {})
  }));
}
export function outputRows(node: GraphNode, catalog: Catalog): CardOutputRow[] {
  const entries = Object.entries(describe(node, catalog).output?.properties ?? {});
  if (!entries.length) return [{ key: '', label: '', type: 'any', path: nodePath(node.id) }];
  return entries.map(([key, spec]) => ({
    key,
    label: spec.title || key,
    type: schemaType(spec),
    path: fieldPath(node.id, key),
    help: [spec.title || key, spec.description, schemaType(spec)].filter(Boolean).join(' · ')
  }));
}
export function cardFields(node: GraphNode, catalog: Catalog, graph: Graph) {
  return { inputs: inputRows(node, catalog, graph), outputs: outputRows(node, catalog) };
}
