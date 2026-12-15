import { parseTree } from 'jsonc-parser';
import type { Node, ParseError } from 'jsonc-parser';
import type { Schema, Values } from '@/utils/workflow/graph';
import { isObject, portable } from '@/utils/workflow/graph';

export const scalarTypes = ['string', 'integer', 'number', 'boolean'];
const titles = new Map(
  Object.entries({
    title: '标题',
    total_duration: '总时长',
    scenes: '分镜列表',
    index: '序号',
    duration: '时长',
    image_prompt: '画面提示词',
    video_prompt: '运镜提示词',
    narration: '旁白'
  })
);

type Problem = 'agentJSON' | 'agentObject' | 'agentKey' | 'agentDuplicate' | 'agentNull' | 'agentEmpty' | 'agentMixed';

export class ExampleError extends Error {
  constructor(
    readonly reason: Problem,
    readonly path: string
  ) {
    super(path + ' · ' + reason);
  }
}

function validKey(key: string) {
  return (
    key.trim() &&
    !/[{}\p{Cc}]/u.test(key) &&
    !['constructor', 'prototype', '__proto__'].includes(key) &&
    portable({ [key]: '' })
  );
}

// Compare every item, including nested objects, without retaining example values.
function merge(a: Schema, b: Schema, path: string) {
  if (a.type !== b.type) {
    if ([a.type, b.type].every(t => t === 'integer' || t === 'number')) {
      a.type = 'number';
      return;
    }
    throw new ExampleError('agentMixed', path);
  }
  if (a.items && b.items) merge(a.items, b.items, path + '[]');
  if (a.properties && b.properties) {
    const keys = new Set([...Object.keys(a.properties), ...Object.keys(b.properties)]);
    for (const key of keys) {
      const child = path + '.' + key;
      if (!Object.hasOwn(a.properties, key) || !Object.hasOwn(b.properties, key))
        throw new ExampleError('agentMixed', child);
      merge(a.properties[key], b.properties[key], child);
    }
  }
}

function infer(node: Node, path: string): Schema {
  const children = node.children ?? [];
  if (node.type === 'object') {
    if (!children.length) throw new ExampleError('agentObject', path);
    const properties: Record<string, Schema> = {};
    for (const entry of children) {
      const [name, value] = entry.children!;
      const key = String(name.value);
      const child = path + '.' + key;
      if (!validKey(key)) throw new ExampleError('agentKey', child);
      if (Object.hasOwn(properties, key)) throw new ExampleError('agentDuplicate', child);
      properties[key] = {
        ...infer(value, child),
        title: titles.get(key) ?? (/\p{Script=Han}/u.test(key) ? key : '字段 ' + key)
      };
    }
    return {
      type: 'object',
      properties,
      required: Object.keys(properties),
      additionalProperties: false
    };
  }
  if (node.type === 'array') {
    if (!children.length) throw new ExampleError('agentEmpty', path);
    const items = infer(children[0], path + '[0]');
    for (let i = 1; i < children.length; i++) {
      const child = path + '[' + i + ']';
      merge(items, infer(children[i], child), child);
    }
    return { type: 'array', items };
  }
  if (node.type === 'null') throw new ExampleError('agentNull', path);
  if (node.type === 'number' && !Number.isFinite(node.value)) throw new ExampleError('agentJSON', path);
  return {
    type: node.type === 'number' && Number.isInteger(node.value) ? 'integer' : node.type
  };
}

export function inferAgentOutput(text: string) {
  const errors: ParseError[] = [];
  const root = parseTree(text, errors, {
    disallowComments: true,
    allowTrailingComma: false
  });
  if (errors.length || !root) {
    const lines = text.slice(0, errors[0]?.offset ?? 0).split('\n');
    throw new ExampleError('agentJSON', lines.length + ':' + (lines.at(-1)!.length + 1));
  }
  if (root.type !== 'object') throw new ExampleError('agentObject', '$');
  return infer(root, '$');
}

function validField(spec: unknown): spec is Schema {
  if (!isObject(spec) || typeof spec.type !== 'string') return false;
  if (Object.hasOwn(spec, 'title') && (typeof spec.title !== 'string' || !spec.title.trim())) return false;
  const allowed =
    spec.type === 'object'
      ? ['properties', 'required', 'additionalProperties']
      : spec.type === 'array'
        ? ['items']
        : [];
  if (Object.keys(spec).some(key => !['type', 'title', ...allowed].includes(key))) return false;
  if (spec.type === 'array') return validField(spec.items);
  if (spec.type !== 'object') return scalarTypes.includes(spec.type);
  const props = spec.properties;
  const keys = spec.required;
  return (
    isObject(props) &&
    spec.additionalProperties === false &&
    Array.isArray(keys) &&
    keys.length > 0 &&
    keys.length === Object.keys(props).length &&
    new Set(keys).size === keys.length &&
    keys.every(k => typeof k === 'string' && validKey(k) && Object.hasOwn(props, k) && validField(props[k]))
  );
}

export function outputDefinition(config: Values) {
  const schema = config.output_schema;
  return config.output_mode === 'structured' && validField(schema) && schema.type === 'object' ? schema : undefined;
}

export function agentOutput(config: Values, base?: Schema | null): Schema | undefined {
  if (config.output_mode === undefined) return base ?? undefined;
  const properties = { ...base?.properties };
  const schema = outputDefinition(config);
  if (schema)
    properties.structured = {
      ...schema,
      title: properties.structured?.title ?? '结构化结果'
    };
  else delete properties.structured;
  return {
    ...base,
    type: 'object',
    properties,
    required: [...(base?.required ?? []), ...(schema ? ['structured'] : [])]
  };
}
