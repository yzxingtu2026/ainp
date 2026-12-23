import { templateFields, templateParts } from '@/utils/workflow/template';
import { manualInput, validManualInput } from '@/utils/workflow/manual-input';
import { aggregateGroups, aggregateShape, validGroupName } from '@/utils/workflow/aggregate';
import type { AggregateGroup } from '@/utils/workflow/aggregate';
import { connectedDag } from '@/utils/workflow/draft-run';
import { validBranch } from '@/utils/workflow/branch';
import type { Capability, Catalog } from '@/service/api/workflows';
import { deriveEventOutput, scannableEventConfig, validEventConfig } from '@/utils/workflow/action-event';
import {
  isObject,
  matches,
  portable,
  urlArgumentAcceptable,
  bindingSources,
  upstreamIds
} from '@/utils/workflow/graph';
import type { Graph, GraphNode, Schema } from '@/utils/workflow/graph';
import { imageSourceSchema, mediaConfigPortable, mediaFields } from '@/utils/workflow/media-ref';
import { mediaNodeKind, generationKind } from '@/utils/workflow/media';

import { agentOutput } from './agent-output';
import { agentInput, agentIssue } from './agent';
import { generationInput } from './generation';
import { bodyOf, entryNode, placementIssue, terminal } from '@/utils/workflow/iteration';

export function paletteActions(catalog: Catalog) {
  return catalog.actions.filter(action => action.workflow_candidate);
}

export function projectCapability(code: string, capability: Capability) {
  return {
    connector_code: code,
    capability: capability.name,
    fingerprint: capability.fingerprint
  };
}
const identityConfigKeys: Record<string, readonly string[]> = {
  action: ['action_id'],
  'connector.call': ['connector_code', 'capability', 'fingerprint'],
  agent: ['agent_code', 'agent_version', 'reference_tools']
};
export function panelConfigSchema(node: GraphNode, catalog: Catalog): Schema {
  const info = describe(node, catalog);
  const schema = info.type?.config_schema ?? {};
  const hidden = new Set(identityConfigKeys[node.type] ?? []);
  if (info.input?.properties) {
    hidden.add('arguments');
    hidden.add('mapping');
  }
  return {
    ...schema,
    properties: Object.fromEntries(Object.entries(schema.properties ?? {}).filter(([key]) => !hidden.has(key))),
    required: schema.required?.filter(key => !hidden.has(key))
  };
}
// A user-edited schema can be incomplete while typing. Only project JSON
// field metadata into the picker, never renderer hints from a script.
function scriptField(value: unknown): Schema {
  if (!isObject(value)) return {};
  const field: Schema = {};
  if (typeof value.type === 'string') field.type = value.type;
  if (typeof value.title === 'string') field.title = value.title;
  if (typeof value.description === 'string') field.description = value.description;
  if (value.additionalProperties === false) field.additionalProperties = false;
  if (isObject(value.properties))
    field.properties = Object.fromEntries(
      Object.entries(value.properties).map(([key, child]) => [key, scriptField(child)])
    );
  if (isObject(value.items)) field.items = scriptField(value.items);
  return field;
}
export function describe(node: GraphNode, catalog: Catalog, graph?: Graph, cache = new Map<string, Schema>()) {
  const type = catalog.node_types.find(n => n.id === node.type);
  const action = node.type === 'action' ? catalog.actions.find(a => a.action_id === node.config.action_id) : undefined;
  const capability =
    node.type === 'connector.call' &&
    catalog.previews &&
    Object.hasOwn(catalog.previews, String(node.config.connector_code))
      ? catalog.previews?.[String(node.config.connector_code)]?.find(
          c => c.name === node.config.capability && c.fingerprint === node.config.fingerprint
        )
      : undefined;
  const generationType = generationKind(node.type, type);
  const modelInput = node.type === 'agent' || generationType ? type?.config_schema.properties?.arguments : undefined;
  const manual =
    node.type === 'trigger.manual' && isObject(node.config.input_schema)
      ? mediaFields(node.config.input_schema as Schema)
      : undefined;
  const scriptOutput =
    node.type === 'script' && isObject(node.config.output_schema) ? scriptField(node.config.output_schema) : undefined;
  const output =
    node.type === 'agent'
      ? agentOutput(node.config, type?.output_schema)
      : node.type === 'aggregate' && graph
        ? aggregateOutput(node, graph, catalog, cache)
        : node.type === 'iteration'
          ? iterationOutput(node, catalog)
          : node.type === 'trigger.action_event'
            ? deriveEventOutput(node.config, catalog)
            : (scriptOutput ?? manual ?? action?.output_schema ?? type?.output_schema);
  const mediaKind = mediaNodeKind(node.type, type);
  const attachment = output?.properties?.attachment_id;
  const generation =
    generationType && modelInput
      ? generationInput(generationType, node.config, modelInput, catalog.media_models ?? [])
      : undefined;
  return {
    type,
    capability,
    input:
      manual ??
      capability?.input_schema ??
      action?.input_schema ??
      generation ??
      (node.type === 'agent' && modelInput ? agentInput(node.config, modelInput, catalog.agent) : undefined) ??
      (type?.input_schema?.properties ? type.input_schema : undefined),
    action,
    recommendation: action && !action.workflow_candidate ? ('workflow.actionNotRecommended' as const) : undefined,
    description:
      node.description?.trim() ||
      capability?.description?.trim() ||
      action?.description?.trim() ||
      type?.description?.trim() ||
      '',
    title: node.name?.trim() || capability?.name || action?.name || type?.title || node.type,
    output:
      mediaKind && attachment
        ? {
            ...output,
            properties: {
              ...output?.properties,
              attachment_id: { ...attachment, 'x-ainp-media': mediaKind }
            }
          }
        : output
  };
}

/** Derive the run output schema from the end node mapping; undefined keeps the plain value tree. */
export function endOutputSchema(graph: Graph, catalog: Catalog): Schema | undefined {
  const end = graph.nodes.find(node => node.type === 'end');
  if (!end || !isObject(end.config.mapping)) return undefined;
  const entries = Object.entries(end.config.mapping).filter(
    (entry): entry is [string, string] => Boolean(entry[0]) && typeof entry[1] === 'string'
  );
  if (!entries.length) return undefined;
  return {
    type: 'object',
    properties: Object.fromEntries(
      entries.map(([key, path]) => [key, { ...pathSchema(graph, catalog, path), title: key }])
    )
  };
}
// Undefined signals a missing field. An empty schema means its type is unknown.
export function pathSchema(
  graph: Graph,
  catalog: Catalog,
  path: unknown,
  cache = new Map<string, Schema>()
): Schema | undefined {
  if (typeof path !== 'string' || /~(?![01])/.test(path)) return;
  const [root, ...segments] = path.split('/');
  let schema: Schema;
  let script = false;
  if (root === '$item' && graph.itemSchema) schema = graph.itemSchema;
  else if (root === '$vars' && graph.itemSchema) {
    const name = segments.shift()?.replaceAll('~1', '/').replaceAll('~0', '~');
    if (!name || !graph.variables?.[name]) return;
    schema = graph.variables[name];
  } else if (root === '$index' && graph.itemSchema && !segments.length) return { type: 'integer' };
  else if (root === '$input' && !graph.itemSchema) schema = manualInput(graph) ?? { type: 'object' };
  else if (root === '$nodes') {
    const id = segments.shift()?.replaceAll('~1', '/').replaceAll('~0', '~');
    const source = graph.nodes.find(n => n.id === id);
    if (!source || (source.type === 'iteration' && graph.itemSchema)) return;
    const info = describe(source, catalog, graph, cache);
    script = source.type === 'script';
    if (source.type === 'branch') schema = { type: 'boolean' };
    else if ((source.type === 'script' && !source.config.output_schema) || source.type === 'connector.call')
      schema = {};
    else schema = (source.type === 'action' ? info.action?.output_schema : info.output) ?? {};
  } else return;
  for (const segment of segments) {
    if (arraySpec(schema)) {
      if (!/^\d+$/.test(segment)) return;
      schema = schema.items ?? {};
    } else {
      const key = segment.replaceAll('~1', '/').replaceAll('~0', '~');
      if (schema.type && candidateType(schema) !== 'object') return;
      if (Object.hasOwn(schema.properties ?? {}, key)) schema = schema.properties![key];
      else if (script ? schema.additionalProperties === false : schema.properties) return;
      else schema = {};
    }
  }
  return schema;
}

function aggregateOutput(node: GraphNode, graph: Graph, catalog: Catalog, cache: Map<string, Schema>): Schema {
  const existing = cache.get(node.id);
  if (existing) return existing;
  // Draft references can form cycles while the user is editing.
  cache.set(node.id, {});
  const properties = Object.fromEntries(
    aggregateGroups(node.config)
      .filter(group => group.name)
      .map(group => [
        group.name,
        {
          ...pathSchema(graph, catalog, group.sources[0], cache),
          title: group.name
        }
      ])
  );
  const schema = { type: 'object', properties };
  cache.set(node.id, schema);
  return schema;
}

function candidateType(schema?: Schema) {
  const type = schema?.type;
  return Array.isArray(type)
    ? type
        .filter(kind => kind !== 'null')
        .sort()
        .join('|')
    : type;
}

export function candidateIssues(graph: Graph, catalog: Catalog, nodeId: string, group: AggregateGroup) {
  let known: string | undefined;
  return group.sources.map(path => {
    if (!path.startsWith('$nodes/') || !validSource(graph, nodeId, path))
      return bindingIssue(graph, catalog, nodeId, path) ?? 'workflow.bindingPathInvalid';
    const schema = pathSchema(graph, catalog, path);
    if (!schema) return 'workflow.bindingFieldMissing';
    const kind = candidateType(schema);
    if (known && kind && known !== kind) return 'workflow.bindingTypeMismatch';
    if (kind) known = kind;
    return undefined;
  });
}

function iterationOutput(node: GraphNode, catalog: Catalog): Schema {
  const body = { ...bodyOf(node.config), itemSchema: {} };
  const fields = Object.entries(isObject(node.config.output) ? node.config.output : {});
  const modes = isObject(node.config.output_modes) ? node.config.output_modes : {};
  const variables = isObject(node.config.variables) ? node.config.variables : {};
  const finalVariables = isObject(node.config.variable_outputs) ? node.config.variable_outputs : {};
  return {
    type: 'object',
    properties: Object.fromEntries([
      ...fields.map(([key, path]) => {
        const source = pathSchema(body, catalog, path) ?? {};
        const mode = modes[key];
        return [
          key,
          mode === 'flatten'
            ? { type: 'array', items: source.items ?? {} }
            : mode === 'first_non_null' || mode === 'last_non_null'
              ? source
              : { type: 'array', items: source }
        ];
      }),
      ...Object.entries(finalVariables).map(([name, variable]) => {
        const declaration = variables[String(variable)];
        return [name, { type: isObject(declaration) ? String(declaration.type) : '' }];
      })
    ])
  };
}

export function scopedBody(graph: Graph, node: GraphNode, catalog: Catalog): Graph {
  // Input schema resolution must not follow self/cyclic iteration inputs.
  return {
    ...bodyOf(node.config),
    itemSchema: pathSchema(graph, catalog, node.config.input)?.items ?? {},
    variables: Object.fromEntries(
      Object.entries(isObject(node.config.variables) ? node.config.variables : {}).map(([name, value]) => [
        name,
        isObject(value) ? { type: String(value.type) } : {}
      ])
    )
  };
}

function validSource(graph: Graph, target: string, path: unknown) {
  if (typeof path !== 'string') return false;
  if (/~(?![01])/.test(path)) return false;
  if (graph.itemSchema && (path === '$index' || path === '$item' || path.startsWith('$item/'))) return true;
  if (graph.itemSchema && path.startsWith('$vars/')) return Boolean(graph.variables?.[path.split('/')[1]]);
  if (path === '$input' || path.startsWith('$input/')) return !graph.itemSchema;
  const [root, encoded] = path.split('/');
  if (root !== '$nodes' || !encoded) return false;
  const source = encoded.replaceAll('~1', '/').replaceAll('~0', '~');
  return bindingSources(graph, target).has(source) && graph.nodes.some(n => n.id === source);
}

export type BindingIssue =
  | 'workflow.bindingPathInvalid'
  | 'workflow.bindingNodeMissing'
  | 'workflow.bindingEdgeMissing'
  | 'workflow.bindingFieldMissing'
  | 'workflow.bindingTypeMismatch';
export function arraySpec(schema?: Schema | null): boolean {
  if (!schema) return false;
  return Array.isArray(schema.type)
    ? schema.type.includes('array')
    : schema.type
      ? schema.type === 'array'
      : Boolean(!schema.properties && schema.items);
}
export function bindingIssue(
  graph: Graph,
  catalog: Catalog,
  target: string,
  path: unknown,
  targetSpec?: Schema
): BindingIssue | undefined {
  const issue = bindingPathIssue(graph, catalog, target, path);
  if (issue || !targetSpec || targetSpec['x-ainp-task-data']) return issue;
  if (targetSpec.generation?.bindList)
    return imageSourceSchema(pathSchema(graph, catalog, path), targetSpec.generation.agentImages !== undefined)
      ? undefined
      : 'workflow.bindingTypeMismatch';
  const sourceType = candidateType(pathSchema(graph, catalog, path));
  const targetType = candidateType(targetSpec);
  if (sourceType && targetType && sourceType !== targetType && !(sourceType === 'integer' && targetType === 'number'))
    return 'workflow.bindingTypeMismatch';
}

function bindingPathIssue(graph: Graph, catalog: Catalog, target: string, path: unknown): BindingIssue | undefined {
  if (typeof path !== 'string' || !path) return 'workflow.bindingPathInvalid';
  if (graph.itemSchema && (path === '$index' || path === '$item' || path.startsWith('$item/')))
    return pathSchema(graph, catalog, path) ? undefined : 'workflow.bindingFieldMissing';
  if (path === '$input' || path.startsWith('$input/'))
    return graph.itemSchema
      ? 'workflow.bindingPathInvalid'
      : pathSchema(graph, catalog, path)
        ? undefined
        : 'workflow.bindingFieldMissing';
  const segments = path.split('/');
  if (segments[0] !== '$nodes' || !segments[1]) return 'workflow.bindingPathInvalid';
  const sourceId = segments[1].replaceAll('~1', '/').replaceAll('~0', '~');
  const source = graph.nodes.find(n => n.id === sourceId);
  if (!source) return 'workflow.bindingNodeMissing';
  if (!bindingSources(graph, target).has(sourceId)) return 'workflow.bindingEdgeMissing';
  if (source.type === 'script') return pathSchema(graph, catalog, path) ? undefined : 'workflow.bindingFieldMissing';
  if (['trigger.manual', 'agent'].includes(source.type) && !pathSchema(graph, catalog, path))
    return 'workflow.bindingFieldMissing';
  let schema = describe(source, catalog, graph).output;
  for (const segment of segments.slice(2)) {
    if (arraySpec(schema)) {
      if (!/^\d+$/.test(segment)) return 'workflow.bindingPathInvalid';
      schema = schema?.items;
      continue;
    }
    const properties = schema?.properties;
    if (!properties) return undefined;
    const key = segment.replaceAll('~1', '/').replaceAll('~0', '~');
    const spec = properties[key];
    if (!spec) return 'workflow.bindingFieldMissing';
    schema = spec;
  }
  return undefined;
}

export function endDraftIssue(graph: Graph, catalog?: Catalog) {
  const ends = graph.nodes.filter(node => node.type === 'end');
  if (ends.length > 1) return 'workflow.endDuplicate';
  const end = ends[0];
  if (!end) return;
  if (Object.keys(end.config).some(key => key !== 'mapping')) return 'workflow.invalid';
  if (graph.edges.some(e => e.source === end.id)) return 'workflow.endOutgoing';
  if (!graph.edges.some(e => e.target === end.id)) return 'workflow.endIncoming';
  const mapping = end.config.mapping;
  if (
    mapping !== undefined &&
    (!isObject(mapping) ||
      Object.entries(mapping).some(
        ([key, path]) =>
          !key || !validSource(graph, end.id, path) || (catalog && bindingIssue(graph, catalog, end.id, path))
      ))
  ) {
    return 'workflow.endMappingInvalid';
  }
}

export function branchDraftIssue(graph: Graph, node: GraphNode, catalog?: Catalog) {
  if (
    node.type === 'branch' &&
    !validBranch(
      node.config,
      path => validSource(graph, node.id, path) && (!catalog || !bindingIssue(graph, catalog, node.id, path))
    )
  )
    return 'workflow.branchInvalid';
}

export function invalidOutputFields(body: Graph, catalog: Catalog, output: Record<string, unknown>) {
  return Object.entries(output)
    .filter(
      ([key, path]) =>
        !key.trim() || typeof path !== 'string' || !path.startsWith('$nodes/') || !pathSchema(body, catalog, path)
    )
    .map(([key]) => key);
}

export function iterationIssue(graph: Graph, node: GraphNode, catalog: Catalog, saving = false) {
  const config = node.config;
  const schema = pathSchema(graph, catalog, config.input);
  if (!schema || (schema.type && !arraySpec(schema)) || bindingIssue(graph, catalog, node.id, config.input))
    return 'workflow.iterationInputInvalid';
  const pred = graph.edges.filter(e => e.target === node.id);
  if (
    pred.length > 1 ||
    graph.edges.filter(e => e.source === node.id).length > 1 ||
    (String(config.input).startsWith('$nodes/') &&
      !pred.some(e => e.source === String(config.input).split('/')[1]?.replaceAll('~1', '/').replaceAll('~0', '~')))
  )
    return 'workflow.iterationPorts';
  const limit = config.max_iterations ?? 100;
  if (
    typeof limit !== 'number' ||
    !Number.isInteger(limit) ||
    limit < 1 ||
    limit > 1000 ||
    !['fail', 'skip'].includes(String(config.on_item_error ?? 'fail'))
  )
    return 'workflow.iterationPolicyInvalid';
  if (!isObject(config.graph) || !Array.isArray(config.graph.nodes) || !Array.isArray(config.graph.edges))
    return 'workflow.iterationEntryInvalid';
  const body = scopedBody(graph, node, catalog);
  for (const child of body.nodes) {
    const issue = placementIssue(child.type, true);
    if (issue) return issue;
  }
  if (body.edges.some(edge => terminal(body.nodes.find(child => child.id === edge.source)?.type ?? '')))
    return 'workflow.iterationEntryInvalid';
  const entry = entryNode(body);
  if (!entry || !connectedDag(body, entry.id)) return 'workflow.iterationEntryInvalid';
  if (!isObject(config.output) || invalidOutputFields(body, catalog, config.output).length)
    return 'workflow.iterationOutputInvalid';
  const modes = isObject(config.output_modes) ? config.output_modes : {};
  for (const [key, mode] of Object.entries(modes)) {
    if (!(key in config.output) || !['collect', 'flatten', 'first_non_null', 'last_non_null'].includes(String(mode)))
      return 'workflow.iterationOutputInvalid';
    if (mode === 'flatten') {
      const source = pathSchema(body, catalog, config.output[key]);
      if (source?.type && !arraySpec(source)) return 'workflow.iterationOutputInvalid';
    }
  }
  const variables = isObject(config.variables) ? config.variables : {};
  const finalVariables = isObject(config.variable_outputs) ? config.variable_outputs : {};
  const reachable = upstreamIds(graph, node.id);
  for (const [name, declaration] of Object.entries(variables)) {
    if (
      !/^[A-Za-z_][A-Za-z0-9_]*$/.test(name) ||
      name.startsWith('__') ||
      !isObject(declaration) ||
      !['string', 'number', 'boolean', 'object', 'array'].includes(String(declaration.type))
    )
      return 'workflow.iterationOutputInvalid';
    if (declaration.source) {
      const path = String(declaration.source);
      const id = path.startsWith('$nodes/') ? path.split('/')[1]?.replaceAll('~1', '/').replaceAll('~0', '~') : '';
      const source = pathSchema(graph, catalog, path);
      if (
        (!path.startsWith('$input') && !reachable.has(id)) ||
        !source ||
        (source.type &&
          source.type !== declaration.type &&
          !(declaration.type === 'number' && source.type === 'integer'))
      )
        return 'workflow.iterationInputInvalid';
    } else if (
      ((declaration.initial === null || declaration.initial === undefined) && !declaration.nullable) ||
      (declaration.initial !== undefined &&
        declaration.initial !== null &&
        !matches({ type: String(declaration.type) }, declaration.initial))
    ) {
      return 'workflow.iterationOutputInvalid';
    }
  }
  for (const [name, variable] of Object.entries(finalVariables)) {
    if (!name || name in config.output || !(String(variable) in variables)) return 'workflow.iterationOutputInvalid';
  }
  for (const child of body.nodes.filter(item => item.type === 'iteration.set_variable')) {
    const target = String(child.config.target ?? '');
    if (!(target in variables)) return 'workflow.iterationBodyInvalid';
    const declaration = variables[target];
    const type = isObject(declaration) ? String(declaration.type) : '';
    const allowed: Record<string, string[]> = {
      string: ['set', 'concat'],
      number: ['set', 'add', 'subtract'],
      boolean: ['set'],
      object: ['set', 'merge'],
      array: ['set', 'append', 'extend', 'clear']
    };
    if (!allowed[type]?.includes(String(child.config.operation))) return 'workflow.iterationBodyInvalid';
    if (
      child.config.source &&
      (!validSource(body, child.id, child.config.source) || !pathSchema(body, catalog, child.config.source))
    )
      return 'workflow.iterationBodyInvalid';
  }
  if (!validDraft(body, catalog, saving)) return 'workflow.iterationBodyInvalid';
}

export function validDraft(graph: Graph, catalog: Catalog, saving = false): boolean {
  if (endDraftIssue(graph, catalog)) return false;
  const ids = new Set(graph.nodes.map(n => n.id));
  if (ids.size !== graph.nodes.length || graph.edges.some(e => !ids.has(e.source) || !ids.has(e.target))) return false;
  return graph.nodes.every(node => {
    const { type, input } = describe(node, catalog);
    if (placementIssue(node.type, Boolean(graph.itemSchema))) return false;
    if (node.type === 'aggregate') {
      const groups = aggregateGroups(node.config);
      return (
        Boolean(type) &&
        aggregateShape(node.config) &&
        groups.every(
          group => validGroupName(groups, group.name) && !candidateIssues(graph, catalog, node.id, group).some(Boolean)
        )
      );
    }
    if (node.type === 'iteration') return Boolean(type) && !iterationIssue(graph, node, catalog, saving);
    const script = node.type === 'script';
    if (
      script &&
      node.config.output_schema !== undefined &&
      (!isObject(node.config.output_schema) || node.config.output_schema.type !== 'object')
    )
      return false;
    function validTemplates(value: unknown): boolean {
      if (Array.isArray(value)) return value.every(validTemplates);
      if (isObject(value)) return Object.values(value).every(validTemplates);
      if (typeof value !== 'string') return true;
      return templateParts(value, script).every(
        part => !part.path || !bindingIssue(graph, catalog, node.id, part.path)
      );
    }
    for (const [owner, key] of templateFields(node.type, node.config)) {
      const value = owner[key];
      const mapping = node.config.mapping;
      if (script && isObject(mapping) && isObject(value)) {
        if (Object.entries(value).some(([name, item]) => !Object.hasOwn(mapping, name) && !validTemplates(item)))
          return false;
      } else if (!validTemplates(value)) return false;
    }
    const scanned = node.type === 'trigger.action_event' ? scannableEventConfig(node.config) : node.config;
    const media = generationKind(node.type, type);
    const urlArgument = type?.config_schema.properties?.arguments?.properties?.url;
    const scanArguments = isObject(scanned.arguments) ? scanned.arguments : undefined;
    const literalURL = urlArgument && scanArguments ? scanArguments.url : undefined;
    const scanTarget =
      scanArguments && typeof literalURL === 'string' && literalURL.trim()
        ? { ...scanned, arguments: { ...scanArguments, url: 'page-url' } }
        : scanned;
    const validConfig =
      media || node.type === 'agent'
        ? mediaConfigPortable(
            node.config,
            media === 'video',
            path => !bindingIssue(graph, catalog, node.id, path, input?.properties?.references),
            node.type === 'agent'
          )
        : node.type === 'end' ||
          node.type === 'branch' ||
          (portable(scanTarget) && (typeof literalURL !== 'string' || urlArgumentAcceptable(literalURL)));
    if (!type || !validConfig || !matches(type.config_schema, node.config)) return false;
    if (node.type === 'agent' && agentIssue(node.config, catalog.agent)) return false;
    if (node.type === 'trigger.manual') return validManualInput(node.config.input_schema);
    if (branchDraftIssue(graph, node, catalog)) return false;
    if (node.type === 'trigger.action_event' && !validEventConfig(node.config, catalog)) return false;
    const mapped = node.config.mapping;
    if (
      (media || Boolean(input) || ['action', 'connector.call', 'script', 'agent'].includes(node.type)) &&
      mapped !== undefined &&
      (!isObject(mapped) ||
        !Object.entries(mapped).every(
          ([key, path]) =>
            !bindingIssue(
              graph,
              catalog,
              node.id,
              path,
              media || node.type === 'agent' ? input?.properties?.[key] : undefined
            )
        ))
    )
      return false;
    if (!input) return true;
    const incompleteSize = saving && media === 'image';
    if (
      Object.entries(input.properties ?? {}).some(
        ([key, field]) => field.generation?.conflict && !(incompleteSize && ['size', 'aspect_ratio'].includes(key))
      )
    )
      return false;
    const mapping = isObject(mapped) ? mapped : {};
    const args = isObject(node.config.arguments) ? node.config.arguments : {};
    const schema = {
      ...input,
      required: input.required?.filter(k => !Object.hasOwn(mapping, k))
    };
    return matches(
      schema,
      Object.fromEntries(
        Object.entries(args).filter(
          ([k]) => !Object.hasOwn(mapping, k) && !(incompleteSize && ['size', 'aspect_ratio'].includes(k))
        )
      )
    );
  });
}
function childPaths(base: string, schema?: Schema | null): { label: string; value: string }[] {
  if (arraySpec(schema)) {
    const value = base + '/0';
    return [{ value, label: '[0] · ' + value }, ...childPaths(value, schema?.items)];
  }
  return Object.entries(schema?.properties ?? {}).flatMap(([key, spec]) => {
    const value = base + '/' + key.replaceAll('~', '~0').replaceAll('/', '~1');
    return [{ value, label: (spec.title || key) + ' · ' + value }, ...childPaths(value, spec)];
  });
}
export function upstream(graph: Graph, id: string, catalog: Catalog) {
  const ids = bindingSources(graph, id);
  return [
    { value: '$input', label: '$input' },
    ...childPaths('$input', manualInput(graph)),
    ...graph.nodes
      .filter(node => ids.has(node.id))
      .flatMap(node => {
        const base = '$nodes/' + node.id.replaceAll('~', '~0').replaceAll('/', '~1');
        const info = describe(node, catalog, graph);
        return [{ value: base, label: info.title }, ...childPaths(base, info.output)];
      })
  ];
}
