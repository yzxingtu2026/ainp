import { isObject, readJson } from './graph';
import type { Schema, Values } from './graph';

export type ValueKind = 'string' | 'number' | 'boolean' | 'object' | 'array';
export const valueKinds: ValueKind[] = ['string', 'number', 'boolean', 'object', 'array'];

export function unsupported(spec: Schema): boolean {
  return ['oneOf', 'anyOf', 'allOf', 'not'].some(key => key in spec);
}

export function isComplex(spec: Schema): boolean {
  return (
    unsupported(spec) || spec.type === 'object' || spec.type === 'array' || Boolean(spec.properties) || Boolean(spec.items)
  );
}

export function complexKind(spec: Schema): 'object' | 'array' {
  if (spec.type === 'array') return 'array';
  if (spec.type === 'object' || spec.properties) return 'object';
  return spec.items ? 'array' : 'object';
}

export function defaultValue(spec?: Schema): unknown {
  if (spec?.enum?.length) return spec.enum[0];
  switch (spec?.type) {
    case 'boolean':
      return false;
    case 'integer':
    case 'number':
      return 0;
    case 'object':
      return {};
    case 'array':
      return [];
    case 'string':
      return '';
    default:
      if (spec?.properties) return {};
      if (spec?.items) return [];
      return '';
  }
}

export function kindOf(value: unknown): ValueKind {
  if (Array.isArray(value)) return 'array';
  if (isObject(value)) return 'object';
  if (typeof value === 'boolean') return 'boolean';
  if (typeof value === 'number' || typeof value === 'bigint') return 'number';
  return 'string';
}

export function kindSpec(kind: ValueKind): Schema {
  return { type: kind };
}

export function convertKind(value: unknown, kind: ValueKind): unknown {
  if (kindOf(value) === kind) return value;
  if (kind === 'string' && (typeof value === 'number' || typeof value === 'bigint' || typeof value === 'boolean'))
    return String(value);
  return defaultValue(kindSpec(kind));
}

export function setKey(value: Values, key: string, item: unknown): Values {
  const next = { ...value, [key]: item };
  if (item === undefined) Reflect.deleteProperty(next, key);
  return next;
}

export interface Entry {
  key: string;
  value: unknown;
}

export function entriesValid(rows: Entry[]): boolean {
  return rows.every(row => row.key !== '') && new Set(rows.map(row => row.key)).size === rows.length;
}

export function fromEntries(rows: Entry[]): Values {
  return Object.fromEntries(rows.filter(row => row.value !== undefined).map(row => [row.key, row.value]));
}

export function moveItem<T>(list: T[], index: number, offset: number): T[] {
  const target = index + offset;
  if (index < 0 || index >= list.length || target < 0 || target >= list.length) return list;
  const next = [...list];
  [next[index], next[target]] = [next[target], next[index]];
  return next;
}

export type JsonState = { status: 'empty' | 'valid' | 'invalid'; value?: unknown };

export function jsonState(text: string): JsonState {
  if (!text.trim()) return { status: 'empty' };
  try {
    return { status: 'valid', value: readJson(text) };
  } catch {
    return { status: 'invalid' };
  }
}

export function shapeMatches(spec: Schema, value: unknown): boolean {
  if (value === undefined) return true;
  return complexKind(spec) === 'array' ? Array.isArray(value) : isObject(value);
}
