import { mediaNodeKind } from './media';
import type { Values } from './graph';
import { isObject } from './graph';

export const scriptTemplateKey = Symbol('scriptTemplates');
export const httpTemplateKeys = ['url', 'body', 'headers', 'query'];
export const argumentTemplateNode = (type: string) =>
  ['action', 'connector.call', 'agent', 'script'].includes(type) || Boolean(mediaNodeKind(type));

export function templateReference(path: string) {
  return '${' + path + '}';
}

export function templateParts(text: string, script = false) {
  const parts: { text: string; path?: string }[] = [];
  let start = 0;
  for (const match of text.matchAll(/\$\{([^{}]+)\}/g)) {
    if (script && !/^\$(?:input|nodes|item|index|vars)(?:\/|$)/.test(match[1])) continue;
    if (match.index > start) parts.push({ text: text.slice(start, match.index) });
    parts.push({ text: match[0], path: match[1] });
    start = match.index + match[0].length;
  }
  if (start < text.length) parts.push({ text: text.slice(start) });
  return parts;
}

export function barePath(text: string) {
  return /^\$(?:(?:input|item|vars)(?:\/|$)|index$|nodes\/)/.test(text.trim());
}

/** Editor sample data for local rendering; mirrors the execution scope. */
export interface TemplateSample {
  input?: unknown;
  nodes?: Record<string, unknown>;
  item?: unknown;
  vars?: Record<string, unknown>;
  index?: number;
}

export function normalizeNewlines(text: string) {
  return text.replace(/\r\n?/g, '\n');
}

/** chars counts Unicode code points (frontend maxLength unit); bytes counts UTF-8 (backend len() unit). */
export function templateTextLength(text: string) {
  return { chars: [...text].length, bytes: new TextEncoder().encode(text).length };
}

function sampleValue(sample: TemplateSample, path: string): { found: boolean; value?: unknown } {
  const [root, ...segments] = path.split('/');
  let current: unknown;
  if (root === '$input') current = sample.input;
  else if (root === '$nodes') current = sample.nodes;
  else if (root === '$item') current = sample.item;
  else if (root === '$vars') current = sample.vars;
  else if (root === '$index' && !segments.length) current = sample.index;
  else return { found: false };
  for (const segment of segments) {
    const key = segment.replaceAll('~1', '/').replaceAll('~0', '~');
    if (Array.isArray(current)) {
      if (!/^\d+$/.test(key) || Number(key) >= current.length) return { found: false };
      current = current[Number(key)];
    } else if (isObject(current) && Object.hasOwn(current, key)) {
      current = current[key];
    } else {
      return { found: false };
    }
  }
  return current === undefined ? { found: false } : { found: true, value: current };
}

/**
 * Local preview of the execution template semantics for string fields: a sole
 * expression keeps a string value, partial interpolation joins scalars and
 * turns null into an empty string. Returns undefined when any reference cannot
 * be resolved from the sample or would not produce a string. Never calls APIs.
 */
export function renderTemplatePreview(text: string, sample?: TemplateSample): string | undefined {
  if (!sample) return undefined;
  const parts = templateParts(text);
  if (!parts.some(part => part.path)) return text;
  if (parts.length === 1 && parts[0].path) {
    const { found, value } = sampleValue(sample, parts[0].path);
    return found && typeof value === 'string' ? value : undefined;
  }
  let out = '';
  for (const part of parts) {
    if (!part.path) {
      out += part.text;
      continue;
    }
    const { found, value } = sampleValue(sample, part.path);
    if (!found) return undefined;
    if (value === null) continue;
    if (
      typeof value === 'string' ||
      typeof value === 'number' ||
      typeof value === 'boolean' ||
      typeof value === 'bigint'
    )
      out += String(value);
    else return undefined;
  }
  return out;
}

// Yield only editable values, never identifiers, rule references or object keys.
export function* templateFields(type: string, config: Values): Generator<[Values, string]> {
  if (type === 'branch') {
    if (typeof config.condition === 'string') yield [config, 'condition'];
    for (const rule of Array.isArray(config.rules) ? config.rules : []) {
      if (isObject(rule) && typeof rule.right === 'string') yield [rule, 'right'];
    }
    return;
  }
  const keys = type === 'http' ? httpTemplateKeys : argumentTemplateNode(type) ? ['arguments'] : [];
  for (const key of keys) if (Object.hasOwn(config, key)) yield [config, key];
}

export function rewriteTemplateSources(type: string, config: Values, replace: (path: string) => string) {
  function rewrite(value: unknown): unknown {
    if (typeof value === 'string') return value.replace(/\$\{(\$nodes\/[^{}]+)\}/g, (_, path) => replace(path));
    if (Array.isArray(value)) return value.map(rewrite);
    if (isObject(value)) return Object.fromEntries(Object.entries(value).map(([key, child]) => [key, rewrite(child)]));
    return value;
  }
  for (const [owner, key] of templateFields(type, config)) owner[key] = rewrite(owner[key]);
}
