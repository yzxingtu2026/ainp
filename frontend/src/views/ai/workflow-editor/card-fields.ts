import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';
import { isObject } from '@/utils/workflow/graph';
import { describe } from './catalog';
import type { BindingIssue } from './catalog';

export interface CardInputRow {
  key: string;
  label: string;
  required: boolean;
  preview?: string;
  badge?: string;
  bindable?: boolean;
  binding?: { path: string; label: string; type?: string; issue?: BindingIssue };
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
  const type = Array.isArray(spec.type) ? spec.type.filter(kind => kind !== 'null').join('|') : spec.type;
  if (type) return type === 'integer' ? 'number' : type;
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
export function outputRows(node: GraphNode, catalog: Catalog, graph?: Graph): CardOutputRow[] {
  const entries = Object.entries(describe(node, catalog, graph).output?.properties ?? {});
  if (!entries.length) return [{ key: '', label: '', type: 'any', path: nodePath(node.id) }];
  return entries.map(([key, spec]) => ({
    key,
    label: spec.title || key,
    type: schemaType(spec),
    path: fieldPath(node.id, key),
    help: [spec.title || key, spec.description, schemaType(spec)].filter(Boolean).join(' · ')
  }));
}
