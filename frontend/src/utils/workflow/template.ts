import type { Values } from './graph';
import { isObject } from './graph';

export const httpTemplateKeys = ['url', 'body', 'headers', 'query'];
export const argumentTemplateNodes = ['action', 'connector.call', 'agent', 'image.generate', 'video.generate'];

export function templateReference(path: string) {
  return '${' + path + '}';
}

export function templateParts(text: string) {
  const parts: { text: string; path?: string }[] = [];
  let start = 0;
  for (const match of text.matchAll(/\$\{([^{}]+)\}/g)) {
    if (match.index > start) parts.push({ text: text.slice(start, match.index) });
    parts.push({ text: match[0], path: match[1] });
    start = match.index + match[0].length;
  }
  if (start < text.length) parts.push({ text: text.slice(start) });
  return parts;
}

export function barePath(text: string) {
  return /^\$(?:(?:input|item)(?:\/|$)|index$|nodes\/)/.test(text.trim());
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
  const keys = type === 'http' ? httpTemplateKeys : argumentTemplateNodes.includes(type) ? ['arguments'] : [];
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
