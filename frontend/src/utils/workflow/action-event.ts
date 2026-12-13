import type { Catalog } from '@/service/api/workflows';
import type { Schema, Values } from './graph';
import { isObject, portable, writeJson } from './graph';

export type CatalogAction = Catalog['actions'][number];
export type EventPath = {
  label: string;
  value: string;
  spec?: Schema;
};

export const maxMapping = 64;
const encoder = new TextEncoder();
export function byteLength(text: string) {
  return encoder.encode(text).length;
}
export function escapeSegment(key: string) {
  return key.replaceAll('~', '~0').replaceAll('/', '~1');
}
export function eventCandidates(catalog: Catalog) {
  return catalog.actions.filter(action => action.event_trigger_candidate);
}
export function findEventAction(catalog: Catalog, actionId: unknown) {
  return typeof actionId === 'string'
    ? eventCandidates(catalog).find(action => action.action_id === actionId)
    : undefined;
}
export function validEventPath(path: unknown): path is string {
  if (typeof path !== 'string' || byteLength(path) > 512) return false;
  if (path === '$input') return true;
  if (!path.startsWith('$input/')) return false;
  return path
    .slice('$input/'.length)
    .split('/')
    .every(segment => segment !== '');
}
export function validMappingKey(key: string) {
  return key !== '' && byteLength(key) <= 128;
}
export function scannableEventConfig(config: Values): Values {
  const rest = { ...config };
  Reflect.deleteProperty(rest, 'filters');
  Reflect.deleteProperty(rest, 'mapping');
  return rest;
}
export function validFilterValue(action: CatalogAction | undefined, path: string, value: unknown): boolean {
  switch (eventPathSpec(action, path)?.type) {
    case 'string':
      return typeof value === 'string';
    case 'number':
      return typeof value === 'number';
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value);
    case 'boolean':
      return typeof value === 'boolean';
    case 'object':
      return isObject(value);
    default:
      return true;
  }
}
function scalarSpec(schema: Schema | undefined): Schema | undefined {
  if (!schema) return undefined;
  return ['string', 'number', 'integer', 'boolean'].includes(schema.type ?? '') ? schema : {};
}
export function eventPathSpec(action: CatalogAction | undefined, path: string): Schema | undefined {
  if (path === '$input') return { type: 'object' };
  if (!validEventPath(path)) return undefined;
  const [root, ...rest] = path.slice('$input/'.length).split('/');
  const field = rest[0]?.replaceAll('~1', '/').replaceAll('~0', '~');
  if (root === 'resource_id' || root === 'resource_type') return rest.length === 0 ? { type: 'string' } : undefined;
  if (root !== 'input' && root !== 'output') return undefined;
  if (rest.length === 0) return { type: 'object' };
  if (rest.length > 1 || !(action?.event_fields?.[root] ?? []).includes(field)) return undefined;
  const schema = root === 'input' ? action?.input_schema : action?.output_schema;
  return scalarSpec(schema?.properties?.[field]);
}
export const resourceFields = ['resource_id', 'resource_type'] as const;
export function eventPaths(action: CatalogAction | undefined): EventPath[] {
  const options: EventPath[] = [{ label: '$input', value: '$input', spec: { type: 'object' } }];
  for (const root of ['input', 'output'] as const) {
    const base = '$input/' + root;
    options.push({ label: base, value: base, spec: { type: 'object' } });
    for (const field of action?.event_fields?.[root] ?? []) {
      const value = base + '/' + escapeSegment(field);
      const spec = eventPathSpec(action, value);
      options.push({ label: (spec?.title || field) + ' · ' + value, value, spec });
    }
  }
  for (const key of action?.event_fields?.resource ? resourceFields : []) {
    const value = '$input/' + key;
    options.push({ label: value, value, spec: { type: 'string' } });
  }
  return options;
}
function normalizedMappingKey(key: string): string | undefined {
  let candidate = key;
  if (candidate === 'id') candidate = 'record';
  else if (candidate === 'ids') candidate = 'records';
  else if (candidate.endsWith('_id')) candidate = candidate.slice(0, -3) + '_ref';
  else if (candidate.endsWith('_ids')) candidate = candidate.slice(0, -4) + '_refs';
  else if (/(^|_)token$/.test(candidate)) candidate += '_value';
  if (candidate !== key && validMappingKey(candidate) && portable({ [candidate]: '' })) return candidate;
  return undefined;
}
export function defaultMapping(action: CatalogAction): { mapping: Values; renamed: number; skipped: number } {
  const mapping: Values = Object.fromEntries(
    (action.event_fields?.resource ? resourceFields : []).map(key => [key, '$input/' + key])
  );
  let count = Object.keys(mapping).length;
  let renamed = 0;
  let skipped = 0;
  for (const field of action.event_fields?.output ?? []) {
    if (count >= maxMapping) {
      skipped += 1;
      continue;
    }
    let key = field;
    if (!validMappingKey(key) || !portable({ [key]: '' })) {
      const candidate = normalizedMappingKey(key);
      if (!candidate || Object.hasOwn(mapping, candidate)) {
        skipped += 1;
        continue;
      }
      key = candidate;
      renamed += 1;
    }
    if (Object.hasOwn(mapping, key)) {
      skipped += 1;
      continue;
    }
    mapping[key] = '$input/output/' + escapeSegment(field);
    count += 1;
  }
  return { mapping, renamed, skipped };
}
export function deriveEventOutput(config: Values, catalog: Catalog): Schema {
  const action = findEventAction(catalog, config.action_id);
  const mapping = isObject(config.mapping) ? config.mapping : {};
  return {
    type: 'object',
    properties: Object.fromEntries(
      Object.entries(mapping).map(([key, path]) => [
        key,
        (typeof path === 'string' ? eventPathSpec(action, path) : undefined) ?? {}
      ])
    )
  };
}
export function validEventConfig(config: Values, catalog: Catalog): boolean {
  const action = findEventAction(catalog, config.action_id);
  if (!action) return false;
  const { filters, mapping } = config;
  if (filters !== undefined) {
    if (!isObject(filters) || Object.keys(filters).length > 32) return false;
    if (
      !Object.entries(filters).every(
        ([path, value]) =>
          validEventPath(path) && byteLength(writeJson(value)) <= 1024 && validFilterValue(action, path, value)
      )
    )
      return false;
  }
  if (mapping !== undefined) {
    if (!isObject(mapping) || Object.keys(mapping).length > maxMapping) return false;
    if (
      !Object.entries(mapping).every(
        ([key, path]) => validMappingKey(key) && validEventPath(path) && portable({ mapping: { [key]: path } })
      )
    )
      return false;
  }
  return true;
}
