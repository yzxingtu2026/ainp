import { workspaceAttachmentMimes, isWorkspaceAttachment } from '@/views/ai/workspace/modules/document-attachment';
import { isObject, isMediaRef, portable } from './graph';
import type { MediaKind, Schema, Values } from './graph';

export const imageFormats = ['image/jpeg', 'image/png', 'image/gif', 'image/webp'];
export const imageRoles = ['first_frame', 'last_frame', 'reference_image'] as const;
export type ImageRole = (typeof imageRoles)[number];
export interface MediaRef {
  attachment_id: string;
  revision: string;
  media_type: MediaKind;
  mime?: string;
}
export type MediaSource = (MediaRef | { path: string }) & { role?: ImageRole };

export const mediaKinds: MediaKind[] = ['image', 'video', 'audio', 'file'];
export const mediaFormats: Record<MediaKind, readonly string[]> = {
  image: imageFormats,
  video: ['video/mp4', 'video/webm', 'video/quicktime'],
  audio: ['audio/mpeg', 'audio/wav', 'audio/ogg', 'audio/mp4', 'audio/flac'],
  file: []
};
export const mediaExtensions: Record<MediaKind, readonly string[]> = {
  image: ['.jpg', '.jpeg', '.png', '.webp', '.gif'],
  video: ['.mp4', '.webm', '.mov'],
  audio: ['.mp3', '.wav', '.ogg', '.m4a', '.flac'],
  file: []
};

export function mediaKindOf(contentType: string): MediaKind {
  if (contentType.startsWith('image/')) return 'image';
  if (contentType.startsWith('video/')) return 'video';
  if (contentType.startsWith('audio/')) return 'audio';
  return 'file';
}

/** Build a pinned reference for a ready attachment of the declared kind. */
export function mediaRef(item: Api.Attachment.Item, kind: MediaKind): MediaRef | undefined {
  if (item.status !== 'ready' || !item.sha256 || mediaKindOf(item.content_type) !== kind) return;
  if (kind === 'image' && !imageFormats.includes(item.content_type)) return;
  return { attachment_id: item.id, revision: item.sha256, media_type: kind, mime: item.content_type };
}

export function imageRef(item: Api.Attachment.Item): MediaRef | undefined {
  return mediaRef(item, 'image');
}

/** Input media values carry only pinned references (no path/role). */
export function validMediaValue(value: unknown, kind: MediaKind, list: boolean): boolean {
  if (list) return Array.isArray(value) && value.every(item => isMediaRef(item, kind));
  return isMediaRef(value, kind);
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

export function agentMediaRef(item: Api.Attachment.Item) {
  if (!isWorkspaceAttachment(item)) return;
  return mediaRef(item, mediaKindOf(item.content_type));
}

export function validAgentSource(value: unknown): value is MediaSource {
  if (!isObject(value) || Object.hasOwn(value, 'role')) return false;
  return (
    validImageSource(value, false) ||
    (isMediaRef(value, 'file') &&
      (value.mime === undefined ||
        workspaceAttachmentMimes.some(mime => !mime.startsWith('image/') && mime === value.mime)))
  );
}

export function imageSourceSchema(schema?: Schema, allowFiles = false): boolean {
  const item = schema?.type === 'array' ? schema.items : schema;
  if (!item) return true;
  if (item['x-ainp-media'] && item['x-ainp-media'] !== 'image' && !(allowFiles && item['x-ainp-media'] === 'file'))
    return false;
  if (!item.type || item.type === 'string') return true;
  return (
    item.type === 'object' &&
    (!item.properties || Boolean(item.properties.attachment_id && !item.properties.media && !item.properties.images))
  );
}

// Manual fields persist a small marker. Expand media markers and recurse into
// structured items/properties so the variable tree can browse sub-fields.
export function mediaFields(schema: Schema): Schema {
  const expand = (field: Schema): Schema => {
    const kind = field['x-ainp-media'];
    if (kind) {
      const ref: Schema = {
        type: 'object',
        'x-ainp-media': kind,
        properties: {
          attachment_id: { type: 'string', title: '附件标识', 'x-ainp-media': kind },
          revision: { type: 'string', title: '附件版本' },
          media_type: { type: 'string', title: '素材类型' },
          mime: { type: 'string', title: '媒体格式' }
        }
      };
      return field.type === 'array' ? { ...field, items: ref } : { ...field, ...ref };
    }
    const next: Schema = { ...field };
    if (field.items) next.items = expand(field.items);
    if (field.properties) {
      next.properties = Object.fromEntries(
        Object.entries(field.properties).map(([key, child]) => [key, expand(child)])
      );
    }
    return next;
  };
  if (!schema.properties) return schema;
  return {
    ...schema,
    properties: Object.fromEntries(Object.entries(schema.properties).map(([key, field]) => [key, expand(field)]))
  };
}

export function mediaConfigPortable(
  config: Values,
  video: boolean,
  validPath: (path: string) => boolean,
  agent = false
) {
  if (!isObject(config.arguments) || !Object.hasOwn(config.arguments, 'references')) return portable(config);
  const { references, ...rest } = config.arguments;
  return (
    portable({ ...config, arguments: rest }) &&
    Array.isArray(references) &&
    references.length > 0 &&
    references.every(
      item =>
        (agent ? validAgentSource(item) : validImageSource(item, video)) && (!('path' in item) || validPath(item.path))
    )
  );
}
