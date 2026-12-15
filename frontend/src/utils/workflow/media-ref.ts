import { isObject, portable } from './graph';
import type { Schema, Values } from './graph';

export const imageFormats = ['image/jpeg', 'image/png', 'image/gif', 'image/webp'];
export const imageRoles = ['first_frame', 'last_frame', 'reference_image'] as const;
export type ImageRole = (typeof imageRoles)[number];
export interface MediaRef {
  attachment_id: string;
  revision: string;
  media_type: 'image' | 'video' | 'audio';
  mime?: string;
}
export type MediaSource = (MediaRef | { path: string }) & { role?: ImageRole };

export function imageRef(item: Api.Attachment.Item): MediaRef | undefined {
  if (item.status !== 'ready' || !item.sha256 || !imageFormats.includes(item.content_type)) return;
  return { attachment_id: item.id, revision: item.sha256, media_type: 'image', mime: item.content_type };
}

export function validImageSource(value: unknown, video: boolean, paths = true): value is MediaSource {
  if (!isObject(value)) return false;
  if (value.role !== undefined && (!video || !imageRoles.some(role => role === value.role))) return false;
  if (typeof value.path === 'string')
    return (
      paths &&
      !value.path.includes('${') &&
      portable(value.path) &&
      Object.keys(value).every(k => ['path', 'role'].includes(k))
    );
  return (
    Object.keys(value).every(k => ['attachment_id', 'revision', 'media_type', 'mime', 'role'].includes(k)) &&
    typeof value.attachment_id === 'string' &&
    /^[a-f\d]{8}(?:-[a-f\d]{4}){3}-[a-f\d]{12}$/i.test(value.attachment_id) &&
    typeof value.revision === 'string' &&
    /^[a-f\d]{64}$/.test(value.revision) &&
    value.media_type === 'image' &&
    (value.mime === undefined || (typeof value.mime === 'string' && imageFormats.includes(value.mime)))
  );
}

export function imageSourceSchema(schema?: Schema): boolean {
  const item = schema?.type === 'array' ? schema.items : schema;
  if (!item) return true;
  if (item['x-ainp-media'] && item['x-ainp-media'] !== 'image') return false;
  if (!item.type || item.type === 'string') return true;
  return (
    item.type === 'object' &&
    (!item.properties || Boolean(item.properties.attachment_id && !item.properties.media && !item.properties.images))
  );
}

// Manual fields persist a small marker. Expand only for variable browsing.
export function mediaFields(schema: Schema): Schema {
  if (!schema.properties) return schema;
  const properties: Record<string, Schema> = {};
  for (const [key, field] of Object.entries(schema.properties)) {
    if (field['x-ainp-media'] !== 'image') {
      properties[key] = field;
      continue;
    }
    const image: Schema = {
      type: 'object',
      'x-ainp-media': 'image',
      properties: {
        attachment_id: { type: 'string', title: '附件标识', 'x-ainp-media': 'image' },
        revision: { type: 'string', title: '附件版本' },
        media_type: { type: 'string', title: '素材类型' },
        mime: { type: 'string', title: '媒体格式' }
      }
    };
    properties[key] = field.type === 'array' ? { ...field, items: image } : { ...field, ...image };
  }
  return { ...schema, properties };
}

export function mediaConfigPortable(config: Values, video: boolean, validPath: (path: string) => boolean) {
  if (!isObject(config.arguments) || !Object.hasOwn(config.arguments, 'references')) return portable(config);
  const { references, ...rest } = config.arguments;
  return (
    portable({ ...config, arguments: rest }) &&
    Array.isArray(references) &&
    references.length > 0 &&
    references.every(item => validImageSource(item, video) && (!('path' in item) || validPath(item.path)))
  );
}
