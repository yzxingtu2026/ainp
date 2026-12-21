import { acceptsSize } from './image-size';
import type { GenerationModel } from '@/service/api/workflows';
import { isObject, matches } from '@/utils/workflow/graph';
import type { GenerationMode, Schema, Values } from '@/utils/workflow/graph';
import { templateParts } from '@/utils/workflow/template';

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

// A path may expand to several images at run time. Its declared role and
// position are already known, and the server rechecks the expanded list.
function videoModes(model: GenerationModel, refs: unknown, mapped: boolean): GenerationMode[] {
  if (mapped) return model.modes.filter(mode => mode.min_images > 0);
  if (refs === undefined) return model.modes.filter(mode => mode.min_images === 0);
  if (!Array.isArray(refs) || !refs.length || !refs.every(isObject)) return [];
  const sources = refs.map(ref => ref.path ?? ref.attachment_id);
  if (new Set(sources).size !== refs.length) return [];
  return model.modes.filter(mode => {
    if (refs.length < mode.min_images || refs.length > mode.max_images) return false;
    if (mode.roles?.[0] === 'reference_image') return refs.every(ref => ref.role === 'reference_image');
    return refs.length === mode.roles?.length && refs.every((ref, index) => ref.role === mode.roles?.[index]);
  });
}

export function generationInput(
  kind: GenerationModel['kind'],
  config: Values,
  base: Schema,
  models: GenerationModel[]
): Schema {
  const args = isObject(config.arguments) ? config.arguments : {};
  const mapping = isObject(config.mapping) ? config.mapping : {};
  const alias = args.model_alias;
  const templateAlias = typeof alias === 'string' && /^\$\{[^{}]+\}$/.test(alias);
  const dynamic = Object.hasOwn(mapping, 'model_alias') || templateAlias;
  const options = models.filter(m => m.kind === kind);
  const selected = options.find(m => (alias === undefined ? m.default : m.alias === alias));
  const candidates = dynamic ? options : options.filter(m => m === selected);
  const main = base.properties?.text ? 'text' : 'prompt';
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
    [main]: base.properties?.[main] ?? { type: 'string' }
  };
  const keys = new Set([
    ...candidates.flatMap(m => Object.keys(m.parameters)),
    ...(!candidates.length && base.properties?.voice ? Object.keys(base.properties) : []),
    ...Object.keys(args),
    ...Object.keys(mapping)
  ]);
  const imageOrder = ['references', 'aspect_ratio', 'size', 'n', 'output_format', 'background', 'watermark'];
  const ordered = kind === 'image' ? [...new Set([...imageOrder.filter(key => keys.has(key)), ...keys])] : keys;
  for (const key of ordered) {
    if (key === 'model_alias' || key === main) continue;
    const fields = candidates.flatMap(m => {
      if (!Object.hasOwn(m.parameters, key)) return [];
      if (kind === 'image' && key === 'size' && dynamic && (args.aspect_ratio !== undefined || mapping.aspect_ratio)) {
        const ratios = m.parameters.aspect_ratio;
        if (
          !ratios ||
          (!mapping.aspect_ratio &&
            typeof args.aspect_ratio === 'string' &&
            !templateParts(args.aspect_ratio).some(part => part.path) &&
            !ratios.enum?.includes(args.aspect_ratio))
        )
          return [];
      }
      const parameter = m.parameters[key];
      if (kind !== 'video' || key !== 'ratio') return [parameter];
      const modes = videoModes(m, args.references, Boolean(mapping.references));
      if (!modes.length || modes.every(mode => mode.ratio === 'omit')) return [];
      if (modes.every(mode => mode.ratio)) {
        return [{ ...parameter, enum: parameter.enum?.filter(ratio => modes.some(mode => mode.ratio === ratio)) }];
      }
      return [parameter];
    });
    if (!options.length && !alias && !dynamic && base.properties?.voice && base.properties[key]) {
      properties[key] = base.properties[key];
      continue;
    }
    if (!fields.length && !Object.hasOwn(args, key) && !Object.hasOwn(mapping, key)) {
      // A tenant default can be used without permission to list model aliases.
      if (!candidates.length && base.properties?.voice) properties[key] = base.properties[key];
      continue;
    }
    const field = fields.length ? choices(fields.map(parameterSchema)) : { ...base.properties?.[key] };
    const value = args[key];
    const bound = Object.hasOwn(mapping, key);
    const allowTemplate = field.type === 'string';
    const templated = allowTemplate && typeof value === 'string' && templateParts(value).some(part => part.path);
    const conflict =
      !fields.length ||
      (!bound &&
        !templated &&
        value !== undefined &&
        !fields.some(item => {
          if (item.sizing) return typeof value === 'string' && acceptsSize(value, item.sizing);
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
        generation: {
          conflict:
            conflict || (kind === 'video' && !bound && !candidates.some(m => videoModes(m, value, false).length)),
          bindList: true,
          roles
        }
      };
    } else {
      const imageSizes =
        kind === 'image' && key === 'size' && fields.length
          ? fields.map(item => item.sizing ?? { custom: false, limits: {}, native: item.enum?.map(String) })
          : undefined;
      const advanced = kind === 'image' && ['output_format', 'background', 'watermark'].includes(key);
      properties[key] = {
        ...base.properties?.[key],
        ...field,
        ...(base.properties?.[key]?.['x-ainp-doc-link'] && { title: base.properties[key].title }),
        enum: templated && field.enum ? [...field.enum, value] : field.enum,
        generation: { conflict, advanced, allowTemplate, imageSizes }
      };
    }
  }
  const needsFrame = candidates.length > 0 && candidates.every(m => m.modes.every(mode => mode.min_images > 0));
  const required = needsFrame ? [main, 'references'] : [main];
  if (
    kind === 'speech' &&
    candidates.length &&
    candidates.every(m => m.parameters.voice && !m.parameters.voice.default)
  )
    required.push('voice');
  return { ...base, properties, required };
}
