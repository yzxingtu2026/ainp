import type { GenerationModel } from '@/service/api/workflows';
import { isObject, matches } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import { templateParts } from '@/utils/workflow/template';
import type { MediaKind } from '@/utils/workflow/media';

function parameterSchema(field: GenerationModel['parameters'][string]): Schema {
  if (field.type === 'boolean') return { ...field, enum: [true, false] };
  if (field.type === 'integer' && field.minimum !== undefined && field.maximum !== undefined) {
    const start = field.minimum;
    const range = Array.from({ length: field.maximum - start + 1 }, (_, i) => start + i);
    return { title: field.title, type: field.type, default: field.default, enum: [...(field.special ?? []), ...range] };
  }
  return field;
}

// A bound alias can resolve to any permitted model. Combine choices only for
// editing. The server checks the entire combination against the resolved alias.
function choices(fields: Schema[]): Schema {
  const first = fields[0];
  if (fields.length === 1) return first;
  const values = fields.every(field => field.enum)
    ? Array.from(new Set(fields.flatMap(field => field.enum ?? [])))
    : undefined;
  return { type: first.type, title: first.title, enum: values };
}

export function generationInput(kind: MediaKind, config: Values, base: Schema, models: GenerationModel[]): Schema {
  const args = isObject(config.arguments) ? config.arguments : {};
  const mapping = isObject(config.mapping) ? config.mapping : {};
  const alias = args.model_alias;
  const templateAlias = typeof alias === 'string' && /^\$\{[^{}]+\}$/.test(alias);
  const dynamic = Object.hasOwn(mapping, 'model_alias') || templateAlias;
  const options = models.filter(m => m.kind === kind);
  const selected = options.find(m => (alias === undefined ? m.default : m.alias === alias));
  const candidates = dynamic ? options : options.filter(m => m === selected);
  const properties: Record<string, Schema> = {
    model_alias: {
      ...base.properties?.model_alias,
      type: 'string',
      enum: [...options.map(m => m.alias), ...(templateAlias ? [alias] : [])],
      default: !dynamic && alias === undefined ? selected?.display_name : undefined,
      generation: {
        alias: true,
        labels: options.map(m => `${m.display_name} (${m.alias})`),
        dynamic,
        conflict: dynamic ? !options.length : alias !== undefined && !selected,
        modes: dynamic ? [] : selected?.modes
      }
    },
    prompt: base.properties?.prompt ?? { type: 'string' }
  };
  const keys = new Set([
    ...candidates.flatMap(m => Object.keys(m.parameters)),
    ...Object.keys(args),
    ...Object.keys(mapping)
  ]);
  const imageOrder = ['references', 'size', 'aspect_ratio', 'n', 'output_format', 'background', 'watermark'];
  const ordered = kind === 'image' ? [...new Set([...imageOrder.filter(key => keys.has(key)), ...keys])] : keys;
  for (const key of ordered) {
    if (key === 'model_alias' || key === 'prompt') continue;
    const fields = candidates.flatMap(m => {
      if (!Object.hasOwn(m.parameters, key)) return [];
      if (
        key === 'ratio' &&
        (mapping.references || args.references) &&
        !m.modes.some(mode => mode.min_images && mode.ratio !== 'omit')
      )
        return [];
      return [m.parameters[key]];
    });
    if (!fields.length && !Object.hasOwn(args, key) && !Object.hasOwn(mapping, key)) continue;
    const field = fields.length ? choices(fields.map(parameterSchema)) : { ...base.properties?.[key] };
    const value = args[key];
    const bound = Object.hasOwn(mapping, key);
    const allowTemplate = kind === 'image' && field.type === 'string';
    const templated = allowTemplate && typeof value === 'string' && templateParts(value).some(part => part.path);
    const conflict =
      !fields.length ||
      (!bound &&
        !templated &&
        value !== undefined &&
        !fields.some(item => {
          if (!matches(parameterSchema(item), value)) return false;
          if (typeof value === 'string')
            return Boolean(value.trim()) && (!item.pattern || new RegExp(item.pattern).test(value));
          if (Array.isArray(value))
            return value.length >= (item.minimum ?? 1) && value.length <= (item.maximum ?? Infinity);
          return true;
        }));
    if (key === 'references') {
      const roles =
        kind === 'video' ? [...new Set(candidates.flatMap(m => m.modes.flatMap(mode => mode.roles ?? [])))] : undefined;
      properties[key] = {
        ...field,
        type: 'array',
        maximum: Math.max(0, ...fields.map(item => item.maximum ?? 0)),
        items: base.properties?.references?.items,
        generation: { conflict, bindList: true, roles }
      };
    } else {
      const advanced = kind === 'image' && ['output_format', 'background', 'watermark'].includes(key);
      properties[key] = {
        ...field,
        enum: templated && field.enum ? [...field.enum, value] : field.enum,
        generation: { conflict, advanced, allowTemplate }
      };
    }
  }
  return { ...base, properties, required: ['prompt'] };
}
