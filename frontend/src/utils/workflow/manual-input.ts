import { mediaFields } from './media-ref';
import { isObject, matches, portable } from './graph';
import type { Graph, Schema } from './graph';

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

export function validManualInput(value: unknown): boolean {
  if (value === undefined) return true;
  if (!isObject(value) || value.type !== 'object' || !isObject(value.properties)) return false;
  const { properties, required = [] } = value;
  const entries = Object.entries(properties);
  return (
    entries.length <= 32 &&
    Array.isArray(required) &&
    new Set(required).size === required.length &&
    required.every(key => typeof key === 'string' && Object.hasOwn(properties, key)) &&
    entries.every(
      ([key, spec]) =>
        validFieldKey(key) &&
        isObject(spec) &&
        typeof spec.type === 'string' &&
        inputTypes.some(type => type === spec.type) &&
        typeof spec.title === 'string' &&
        /\p{Script=Han}/u.test(spec.title) &&
        Object.keys(spec).every(name => ['type', 'title', 'description', 'default', 'x-ainp-media'].includes(name)) &&
        (spec['x-ainp-media'] === undefined ||
          (spec['x-ainp-media'] === 'image' &&
            ['array', 'object'].includes(spec.type) &&
            spec.default === undefined)) &&
        (spec.description === undefined || typeof spec.description === 'string') &&
        (spec.default === undefined || matches(spec as Schema, spec.default))
    )
  );
}
