import { templateParts } from '@/utils/workflow/template';
import { manualInput } from '@/utils/workflow/manual-input';
import { aggregateGroups } from '@/utils/workflow/aggregate';
import { editableRules, summarizeRule } from '@/utils/workflow/branch';
import type { BranchRule } from '@/utils/workflow/branch';
import type { Catalog } from '@/service/api/workflows';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';
import { fields, isObject, bindingSources } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { arraySpec, bindingIssue, describe, pathSchema } from './catalog';
import type { BindingIssue } from './catalog';
import { encodeSegment, nodePath, outputRows, schemaType, valuePreview } from './card-fields';
import type { CardInputRow } from './card-fields';
import { nodeTitle } from './node-title';

function decodeSegment(segment: string) {
  return segment.replaceAll('~1', '/').replaceAll('~0', '~');
}

export function bindingLabel(graph: Graph, catalog: Catalog, path: string): string {
  if (graph.itemSchema && path.startsWith('$vars/')) {
    const segments = path.split('/').slice(1);
    const name = decodeSegment(segments.shift() ?? '');
    let schema = graph.variables?.[name];
    if (!schema) return $t('workflow.bindingPathInvalid');
    const names = [$t('workflow.iterationVariables'), name];
    for (const segment of segments) {
      if (arraySpec(schema)) {
        names.push($t('workflow.arrayItem', { index: Number(segment) + 1 }));
        schema = schema?.items;
      } else {
        const key = decodeSegment(segment);
        schema = schema?.properties?.[key];
        names.push(schema?.title ?? key);
      }
    }
    return names.join(' · ');
  }
  if (graph.itemSchema && (path === '$index' || path === '$item' || path.startsWith('$item/'))) {
    if (path === '$index') return $t('workflow.iterationIndex');
    let schema = graph.itemSchema;
    const parts = [$t('workflow.iterationItem')];
    for (const segment of path.split('/').slice(1)) {
      if (arraySpec(schema)) {
        parts.push($t('workflow.arrayItem', { index: Number(segment) + 1 }));
        schema = schema.items ?? {};
      } else {
        const key = decodeSegment(segment);
        schema = schema.properties?.[key] ?? {};
        parts.push(schema.title || key);
      }
    }
    return parts.join(' · ');
  }
  const segments = path.split('/');
  let title: string;
  let schema: Schema | undefined;
  if (segments[0] === '$input') {
    title = $t('workflow.runInput');
    schema = manualInput(graph);
    segments.shift();
  } else {
    if (segments[0] !== '$nodes' || !segments[1]) return $t('workflow.bindingPathInvalid');
    const source = graph.nodes.find(node => node.id === decodeSegment(segments[1]));
    if (!source) return $t('workflow.bindingNodeMissing');
    title = nodeTitle(source, catalog);
    schema = describe(source, catalog, graph).output ?? undefined;
    segments.splice(0, 2);
  }
  if (!segments.length) return title;
  const names: string[] = [];
  for (const segment of segments) {
    if (arraySpec(schema)) {
      names.push($t('workflow.arrayItem', { index: Number(segment) + 1 }));
      schema = schema?.items;
      continue;
    }
    const key = decodeSegment(segment);
    const spec = schema?.properties?.[key];
    names.push(spec?.title || key);
    schema = spec;
  }
  return title + ' · ' + names.join('.');
}

function bindingType(graph: Graph, catalog: Catalog, path: string): string {
  return schemaType(pathSchema(graph, catalog, path));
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
  const issue = bindingIssue(graph, catalog, nodeId, path, target);
  const type = typeof path === 'string' ? bindingType(graph, catalog, path) : 'any';
  return {
    label: typeof path === 'string' ? bindingLabel(graph, catalog, path) : text,
    path: text,
    type,
    issue
  };
}

export interface PickerOption {
  key: string;
  label: string;
  type?: string;
  children?: PickerOption[];
  arrayBase?: string;
}
export function arrayItemOption(base: string, items: Schema | null | undefined, index: number): PickerOption {
  const value = base + '/' + index;
  const children = arraySpec(items) ? [arrayItemOption(value, items?.items, 0)] : fieldOptions(value, items);
  return {
    key: value,
    label: $t('workflow.arrayItem', { index: index + 1 }),
    type: schemaType(items),
    arrayBase: base,
    ...(children.length ? { children } : {})
  };
}
function fieldOptions(base: string, schema?: Schema | null): PickerOption[] {
  return Object.entries(schema?.properties ?? {}).map(([key, spec]) => {
    const value = base + '/' + encodeSegment(key);
    const children = arraySpec(spec) ? [arrayItemOption(value, spec.items, 0)] : fieldOptions(value, spec);
    return { key: value, label: spec.title || key, type: schemaType(spec), ...(children.length ? { children } : {}) };
  });
}
export function retargetArrayItem(option: PickerOption, index: number): PickerOption {
  if (option.arrayBase === undefined) return option;
  const previous = option.key;
  const next = option.arrayBase + '/' + index;
  if (previous === next) return option;
  const rewrite = (item: PickerOption): PickerOption => ({
    ...item,
    key: next + item.key.slice(previous.length),
    ...(item.arrayBase !== undefined && item.arrayBase.startsWith(previous)
      ? { arrayBase: next + item.arrayBase.slice(previous.length) }
      : {}),
    ...(item.children ? { children: item.children.map(rewrite) } : {})
  });
  return { ...rewrite(option), label: $t('workflow.arrayItem', { index: index + 1 }) };
}
export function resolveArrayIndexes(options: PickerOption[], indexes: Record<string, number>): PickerOption[] {
  return options.map(option => {
    const item = option.arrayBase !== undefined ? retargetArrayItem(option, indexes[option.arrayBase] ?? 0) : option;
    return item.children ? { ...item, children: resolveArrayIndexes(item.children, indexes) } : item;
  });
}
export function resolveTypedPath(options: PickerOption[], text: string): string | undefined {
  const trimmed = text.trim();
  const [root] = trimmed.split('/');
  if (['$input', '$item', '$index', '$vars'].includes(root))
    return options.some(o => o.key === root) && (root !== '$index' || root === trimmed) ? trimmed : undefined;
  if (!trimmed.startsWith('$nodes/')) return undefined;
  const segments = trimmed.slice('$nodes/'.length).split('/');
  const roots = options.filter(option => option.key.startsWith('$nodes/'));
  const exact = roots.filter(option => option.key === '$nodes/' + segments[0]);
  const named = exact.length ? exact : roots.filter(option => option.label === segments[0]);
  if (named.length !== 1) return undefined;
  let option = named[0];
  for (const segment of segments.slice(1)) {
    const children = option.children ?? [];
    if (option.type === 'array' && /^\d+$/.test(segment)) {
      const item = children.find(child => child.arrayBase !== undefined);
      if (!item) return undefined;
      option = retargetArrayItem(item, Number(segment));
      continue;
    }
    const exactChild = children.filter(child => child.key === option.key + '/' + segment);
    const namedChild = exactChild.length
      ? exactChild
      : children.filter(child => child.label === decodeSegment(segment));
    if (namedChild.length !== 1) return undefined;
    option = namedChild[0];
  }
  return option.key;
}
export function pickerTree(graph: Graph, catalog: Catalog, nodeId: string | null): PickerOption[] {
  const roots: PickerOption[] = graph.itemSchema
    ? [
        {
          key: '$item',
          label: $t('workflow.iterationItem'),
          type: schemaType(graph.itemSchema),
          children: arraySpec(graph.itemSchema)
            ? [arrayItemOption('$item', graph.itemSchema.items, 0)]
            : fieldOptions('$item', graph.itemSchema)
        },
        { key: '$index', label: $t('workflow.iterationIndex'), type: 'number' }
      ]
    : [
        {
          key: '$input',
          label: $t('workflow.runInput'),
          type: 'object',
          children: fieldOptions('$input', manualInput(graph))
        }
      ];
  if (graph.itemSchema && graph.variables && Object.keys(graph.variables).length) {
    roots.push({
      key: '$vars',
      label: $t('workflow.iterationVariables'),
      type: 'object',
      children: Object.entries(graph.variables).map(([name, spec]) => ({
        key: '$vars/' + encodeSegment(name),
        label: name,
        type: schemaType(spec),
        children: arraySpec(spec)
          ? [arrayItemOption('$vars/' + encodeSegment(name), spec.items, 0)]
          : fieldOptions('$vars/' + encodeSegment(name), spec)
      }))
    });
  }
  const upstream = nodeId === null ? new Set(graph.nodes.map(n => n.id)) : bindingSources(graph, nodeId);
  for (const node of graph.nodes) {
    if (!upstream.has(node.id)) continue;
    const output = describe(node, catalog, graph).output;
    const base = nodePath(node.id);
    const children = arraySpec(output) ? [arrayItemOption(base, output?.items, 0)] : fieldOptions(base, output);
    roots.push({
      key: base,
      label: nodeTitle(node, catalog),
      type: node.type === 'branch' ? 'boolean' : schemaType(output),
      ...(children.length ? { children } : {})
    });
  }
  return nodeId === null ? roots.filter(o => o.key.startsWith('$nodes/')) : roots;
}

export function searchPicker(options: PickerOption[], needle: string): PickerOption[] {
  const text = needle.trim().toLowerCase();
  if (!text) return [];
  const results: PickerOption[] = [];
  const walk = (items: PickerOption[], prefix: string) => {
    for (const item of items) {
      const label = prefix ? prefix + ' · ' + item.label : item.label;
      if (label.toLowerCase().includes(text) || item.key.toLowerCase().includes(text))
        results.push({ key: item.key, label, type: item.type });
      if (item.children) walk(item.children, label);
    }
  };
  walk(options, '');
  return results;
}

export function pickerLabel(options: PickerOption[], key: string): string | undefined {
  for (const option of options) {
    const index =
      option.arrayBase && key.startsWith(option.arrayBase + '/')
        ? key.slice(option.arrayBase.length + 1).split('/')[0]
        : '';
    const item = /^\d+$/.test(index) ? retargetArrayItem(option, Number(index)) : option;
    if (item.key === key) return item.label;
    const nested = item.children && pickerLabel(item.children, key);
    if (nested) return item.label + ' · ' + nested;
  }
  return undefined;
}

function templateLabel(value: unknown, graph: Graph, catalog: Catalog) {
  if (typeof value !== 'string') return value;
  return templateParts(value)
    .map(part => (part.path ? bindingLabel(graph, catalog, part.path) : part.text))
    .join('');
}

export function branchSummary(rule: BranchRule, graph: Graph, catalog: Catalog) {
  return summarizeRule(
    { ...rule, right: templateLabel(rule.right, graph, catalog) },
    path => (path ? bindingLabel(graph, catalog, path) : $t('workflow.pickSource')),
    op => $t(`workflow.branchOps.${op}`)
  );
}

export function inputRows(node: GraphNode, catalog: Catalog, graph: Graph): CardInputRow[] {
  const info = describe(node, catalog);
  if (node.type === 'aggregate')
    return aggregateGroups(node.config).map((group, index) => ({
      key: 'group-' + index,
      label: $t('workflow.aggregateSummary', {
        name: group.name || $t('workflow.endFieldName'),
        count: group.sources.length
      }),
      required: false
    }));
  if (node.type === 'branch')
    return editableRules(node.config).map((rule, index) => ({
      key: 'left:' + index,
      label: branchSummary(rule, graph, catalog),
      required: false
    }));
  if (node.type === 'iteration') {
    const field = fields(info.type?.config_schema).find(item => item.key === 'input');
    const path = typeof node.config.input === 'string' ? node.config.input : '';
    const display = path ? bindingDisplay(graph, catalog, node.id, path, { type: 'array' }) : undefined;
    return [
      {
        key: 'input',
        label: field?.label ?? $t('workflow.iterationInput'),
        required: field?.required ?? true,
        bindable: true,
        ...(display ? { binding: { path, label: display.label, type: display.type, issue: display.issue } } : {})
      }
    ];
  }
  if (node.type === 'action' || node.type === 'connector.call' || node.type === 'agent') {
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
        ...(Object.hasOwn(args, field.key) ? valuePreview(templateLabel(args[field.key], graph, catalog)) : {})
      };
    });
  }
  return fields(info.type?.config_schema).map(field => ({
    key: field.key,
    label: field.label,
    required: field.required,
    ...(Object.hasOwn(node.config, field.key)
      ? valuePreview(
          node.type === 'http' ? templateLabel(node.config[field.key], graph, catalog) : node.config[field.key]
        )
      : {})
  }));
}
export function cardFields(node: GraphNode, catalog: Catalog, graph: Graph) {
  return { inputs: inputRows(node, catalog, graph), outputs: outputRows(node, catalog, graph) };
}
