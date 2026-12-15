import type { AgentCatalog, AgentModel } from '@/service/api/workflows';
import { isObject } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import { outputDefinition } from './agent-output';
import { templateParts } from '@/utils/workflow/template';

export function switchAgentMode(value: Values, mode: 'custom' | 'reference') {
  const next: Values = { mode };
  for (const key of ['output_mode', 'output_schema']) if (Object.hasOwn(value, key)) next[key] = value[key];
  for (const key of ['arguments', 'mapping']) {
    const section = value[key];
    if (isObject(section) && Object.hasOwn(section, 'message')) next[key] = { message: section.message };
  }
  return next;
}

export function agentModels(value: Values, catalog?: AgentCatalog) {
  const args = isObject(value.arguments) ? value.arguments : {};
  const mapping = isObject(value.mapping) ? value.mapping : {};
  const alias = args.model_alias;
  const parts = typeof alias === 'string' ? templateParts(alias) : [];
  const template = parts.length === 1 && Boolean(parts[0].path);
  const dynamic = Boolean(mapping.model_alias) || template;
  const models = catalog?.models ?? [];
  const candidates = models.filter(m => dynamic || m.alias === alias);
  return { alias, template, dynamic, models, candidates };
}

export function agentInput(config: Values, base: Schema, catalog?: AgentCatalog): Schema {
  const message: Schema = {
    ...base.properties?.message,
    'x-ainp-multiline': true,
    'x-ainp-task-data': true
  };
  const properties: Record<string, Schema> = {};
  if (config.mode === 'custom') {
    const { models, alias, dynamic, template, candidates } = agentModels(config, catalog);
    properties.model_alias = {
      ...base.properties?.model_alias,
      type: 'string',
      enum: [...models.map(m => m.alias), ...(template ? [alias] : [])],
      generation: {
        labels: models.map(m => m.display_name + ' (' + m.alias + ')'),
        dynamic,
        conflict: !candidates.length && (dynamic || alias !== undefined)
      }
    };
  }
  properties.message = message;
  return { ...base, properties, required: Object.keys(properties) };
}

export function agentMinimum(model: AgentModel, effort: unknown) {
  if (typeof effort === 'string' && effort)
    return Object.hasOwn(model.efforts, effort) ? model.efforts[effort] : Infinity;
  return (model.default_thinking ?? 0) + 1;
}
function supports(model: AgentModel, value: Values) {
  const limit = value.max_output_tokens ?? model.max_output_tokens;
  const min = agentMinimum(model, value.reasoning_effort);
  if (typeof limit !== 'number' || !Number.isInteger(limit) || limit < min || limit > model.max_output_tokens)
    return false;
  const topP = value.top_p;
  if (topP !== undefined && (typeof topP !== 'number' || topP <= 0 || topP > 1 || (min > 1 && topP < 0.95)))
    return false;
  const temp = value.temperature;
  return (
    temp === undefined ||
    (typeof temp === 'number' && temp >= 0 && temp <= model.max_temperature && (min === 1 || temp === 1))
  );
}

export function agentIssue(value: Values, catalog?: AgentCatalog) {
  if (
    value.output_mode === 'structured'
      ? !outputDefinition(value)
      : value.output_schema !== undefined || (value.output_mode !== undefined && value.output_mode !== 'text')
  )
    return 'workflow.agentInvalidOutput';
  const custom = value.mode === 'custom';
  const args = isObject(value.arguments) ? value.arguments : {};
  const mapping = isObject(value.mapping) ? value.mapping : {};
  const excluded = custom
    ? ['agent_code', 'agent_version', 'reference_tools', 'message_template']
    : ['tools', 'reasoning_effort', 'temperature', 'top_p', 'max_output_tokens'];
  if (
    excluded.some(k => Object.hasOwn(value, k)) ||
    [...Object.keys(args), ...Object.keys(mapping)].some(k => k !== 'message' && !(custom && k === 'model_alias'))
  )
    return 'workflow.agentMismatch';
  if (typeof value.system_prompt === 'string' && templateParts(value.system_prompt).some(p => p.path))
    return 'workflow.agentFixed';
  if (!custom) {
    if (
      !value.agent_code ||
      !value.agent_version ||
      (catalog && !catalog.releases.some(r => r.code === value.agent_code && r.version === value.agent_version))
    )
      return 'workflow.agentMissing';
    return undefined;
  }
  const { candidates } = agentModels(value, catalog);
  if (!candidates.length) return 'workflow.agentModelRequired';
  const tools = Array.isArray(value.tools) ? value.tools : [];
  const available = candidates.filter(m => !tools.length || m.tools);
  if (!available.length || tools.some(id => !catalog?.tools.some(t => t.key === id)))
    return 'workflow.agentInvalidTools';
  if (!available.some(m => supports(m, value))) return 'workflow.agentInvalidOptions';
  return undefined;
}
