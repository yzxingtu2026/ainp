import { mediaFields, mediaKinds } from './media-ref';
import { isObject, matches, portable } from './graph';
import type { Graph, MediaKind, Schema } from './graph';

export const inputTypes = ['string', 'number', 'integer', 'boolean', 'object', 'array'] as const;

export function manualInput(graph: Graph): Schema | undefined {
  const schema = graph.nodes.find(node => node.type === 'trigger.manual')?.config.input_schema;
  return isObject(schema) && schema.type === 'object' ? mediaFields(schema as Schema) : undefined;
}

export function validFieldKey(key: string) {
  return (
    /^[a-z][a-z\d_.-]{0,127}$/i.test(key) && !['constructor', 'prototype'].includes(key) && portable({ [key]: '' })
  );
}

const manualMaxDepth = 4;
const manualMaxItems = 64;
const fieldKeys = [
  'type',
  'title',
  'description',
  'default',
  'x-ainp-media',
  'items',
  'properties',
  'required',
  'minItems',
  'maxItems',
  'x-ainp-max-bytes'
];

function validRequired(required: unknown, properties: Record<string, unknown>): boolean {
  return (
    Array.isArray(required) &&
    new Set(required).size === required.length &&
    required.every(key => typeof key === 'string' && Object.hasOwn(properties, key))
  );
}

function validCount(spec: Record<string, unknown>): boolean {
  const { minItems, maxItems } = spec;
  if (
    minItems !== undefined &&
    (!Number.isInteger(minItems) || (minItems as number) < 0 || (minItems as number) > manualMaxItems)
  )
    return false;
  if (
    maxItems !== undefined &&
    (!Number.isInteger(maxItems) || (maxItems as number) < 1 || (maxItems as number) > manualMaxItems)
  )
    return false;
  return typeof minItems !== 'number' || typeof maxItems !== 'number' || minItems <= maxItems;
}

function validField(spec: unknown, depth: number): boolean {
  if (!isObject(spec) || depth > manualMaxDepth) return false;
  if (typeof spec.type !== 'string' || !inputTypes.some(type => type === spec.type)) return false;
  if (typeof spec.title !== 'string' || !/\p{Script=Han}/u.test(spec.title)) return false;
  if (!Object.keys(spec).every(name => fieldKeys.includes(name))) return false;
  if (spec.description !== undefined && typeof spec.description !== 'string') return false;
  if (!validCount(spec)) return false;
  const list = spec.type === 'array';
  const media = spec['x-ainp-media'];
  if (media !== undefined) {
    if (!mediaKinds.includes(media as MediaKind) || !['array', 'object'].includes(spec.type)) return false;
    if (
      spec.default !== undefined ||
      spec.items !== undefined ||
      spec.properties !== undefined ||
      spec.required !== undefined
    )
      return false;
    if (!list && (spec.minItems !== undefined || spec.maxItems !== undefined)) return false;
    const maxBytes = spec['x-ainp-max-bytes'];
    return maxBytes === undefined || (Number.isInteger(maxBytes) && (maxBytes as number) > 0);
  }
  if (spec['x-ainp-max-bytes'] !== undefined) return false;
  if (!list && (spec.minItems !== undefined || spec.maxItems !== undefined)) return false;
  if (spec.items !== undefined && (!list || !validField(spec.items, depth + 1))) return false;
  if (spec.properties !== undefined) {
    if (spec.type !== 'object' || !isObject(spec.properties)) return false;
    const entries = Object.entries(spec.properties);
    if (entries.length > 32 || !validRequired(spec.required ?? [], spec.properties)) return false;
    if (!entries.every(([key, child]) => validFieldKey(key) && validField(child, depth + 1))) return false;
  } else if (spec.required !== undefined) {
    return false;
  }
  if (spec.default !== undefined) {
    if (spec.items !== undefined || spec.properties !== undefined) return false;
    if (!matches(spec as Schema, spec.default)) return false;
  }
  return true;
}

export function validManualInput(value: unknown): boolean {
  if (value === undefined) return true;
  if (!isObject(value) || value.type !== 'object' || !isObject(value.properties)) return false;
  const entries = Object.entries(value.properties);
  return (
    entries.length <= 32 &&
    validRequired(value.required ?? [], value.properties) &&
    entries.every(([key, spec]) => validFieldKey(key) && validField(spec, 0))
  );
}
