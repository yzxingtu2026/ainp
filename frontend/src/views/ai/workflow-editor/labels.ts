import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';
import { fields, isObject } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { bindingIssue, describe } from './catalog';
import type { BindingIssue } from './catalog';
import { encodeSegment, nodePath, outputRows, schemaType, valuePreview } from './card-fields';
import type { CardInputRow } from './card-fields';
import { nodeTitle } from './node-title';

function decodeSegment(segment: string) {
  return segment.replaceAll('~1', '/').replaceAll('~0', '~');
}

export function bindingLabel(graph: Graph, catalog: Catalog, path: string): string {
  if (path === '$input') return $t('workflow.runInput');
  if (path.startsWith('$input/'))
    return $t('workflow.runInput') + ' · ' + path.slice('$input/'.length).split('/').map(decodeSegment).join('.');
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return $t('workflow.bindingPathInvalid');
  const source = graph.nodes.find(node => node.id === decodeSegment(segments[1]));
  if (!source) return $t('workflow.bindingNodeMissing');
  const title = nodeTitle(source, catalog);
  if (segments.length === 2) return title;
  let schema = describe(source, catalog).output;
  const names: string[] = [];
  for (const segment of segments.slice(2)) {
    const key = decodeSegment(segment);
    const spec = schema?.properties?.[key];
    names.push(spec?.title || key);
    schema = spec;
  }
  return title + ' · ' + names.join('.');
}

function bindingType(graph: Graph, catalog: Catalog, path: string): string {
  if (path === '$input') return 'object';
  if (path.startsWith('$input/')) return 'any';
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return 'any';
  const source = graph.nodes.find(node => node.id === decodeSegment(segments[1]));
  if (!source) return 'any';
  let schema = describe(source, catalog).output;
  for (const segment of segments.slice(2)) {
    const spec = schema?.properties?.[decodeSegment(segment)];
    if (!spec) return 'any';
    schema = spec;
  }
  return schemaType(schema);
}

export interface BindingDisplay {
  label: string;
  path: string;
  type: string;
  issue?: BindingIssue;
}
export function bindingDisplay(
  graph: Graph,
  catalog: Catalog,
  nodeId: string,
  path: unknown,
  target?: Schema
): BindingDisplay {
  const text = typeof path === 'string' ? path : String(path);
  const issue = bindingIssue(graph, catalog, nodeId, path);
  const type = typeof path === 'string' ? bindingType(graph, catalog, path) : 'any';
  const targetType = schemaType(target);
  return {
    label: typeof path === 'string' ? bindingLabel(graph, catalog, path) : text,
    path: text,
    type,
    issue:
      issue ??
      (target && type !== 'any' && targetType !== 'any' && type !== targetType
        ? 'workflow.bindingTypeMismatch'
        : undefined)
  };
}

export interface PickerOption {
  key: string;
  label: string;
  type?: string;
  children?: PickerOption[];
}
function fieldOptions(base: string, schema?: Schema | null): PickerOption[] {
  return Object.entries(schema?.properties ?? {}).map(([key, spec]) => {
    const value = base + '/' + encodeSegment(key);
    const children = fieldOptions(value, spec);
    return { key: value, label: spec.title || key, type: schemaType(spec), ...(children.length ? { children } : {}) };
  });
}
export function pickerTree(graph: Graph, catalog: Catalog, nodeId: string): PickerOption[] {
  const roots: PickerOption[] = [{ key: '$input', label: $t('workflow.runInput'), type: 'object' }];
  const seen = new Set<string>();
  for (const edge of graph.edges) {
    if (edge.target !== nodeId || seen.has(edge.source)) continue;
    const node = graph.nodes.find(item => item.id === edge.source);
    if (!node) continue;
    seen.add(node.id);
    const children = fieldOptions(nodePath(node.id), describe(node, catalog).output);
    roots.push({
      key: nodePath(node.id),
      label: nodeTitle(node, catalog),
      type: 'object',
      ...(children.length ? { children } : {})
    });
  }
  return roots;
}

export function searchPicker(options: PickerOption[], needle: string): PickerOption[] {
  const text = needle.trim().toLowerCase();
  if (!text) return [];
  const results: PickerOption[] = [];
  const walk = (items: PickerOption[], prefix: string) => {
    for (const item of items) {
      const label = prefix ? prefix + ' · ' + item.label : item.label;
      if (label.toLowerCase().includes(text)) results.push({ key: item.key, label, type: item.type });
      if (item.children) walk(item.children, label);
    }
  };
  walk(options, '');
  return results;
}

export function pickerLabel(options: PickerOption[], key: string): string | undefined {
  for (const item of options) {
    if (item.key === key) return item.label;
    const nested = item.children && pickerLabel(item.children, key);
    if (nested) return item.label + ' · ' + nested;
  }
  return undefined;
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
        const display = bindingDisplay(graph, catalog, node.id, path, field.spec);
        return {
          key: field.key,
          label: field.label,
          required: field.required,
          bindable: true,
          binding: { path, label: display.label, type: display.type, issue: display.issue }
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
export function cardFields(node: GraphNode, catalog: Catalog, graph: Graph) {
  return { inputs: inputRows(node, catalog, graph), outputs: outputRows(node, catalog) };
}
