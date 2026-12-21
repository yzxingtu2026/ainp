import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import type { Catalog, GenerationModel } from '@/service/api/workflows';
import type { Schema } from './graph';

export type MediaKind = 'image' | 'video' | 'audio';
export interface MediaValue {
  kind: MediaKind;
  url: string;
  contentType: string;
}

/** 附件 ID 媒体：工作流生成节点输出 attachment_id，缩略与查看走统一附件链路。 */
export interface MediaAttachmentValue {
  kind: MediaKind;
  attachmentId: string;
  revision?: string;
  contentType: string;
}

export type SnapshotMedia = MediaValue | MediaAttachmentValue;

export function isMediaAttachment(media: SnapshotMedia): media is MediaAttachmentValue {
  return 'attachmentId' in media;
}

const imageExtensions: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  webp: 'image/webp',
  bmp: 'image/bmp',
  svg: 'image/svg+xml'
};
const videoExtensions: Record<string, string> = {
  mp4: 'video/mp4',
  webm: 'video/webm',
  mov: 'video/quicktime',
  m4v: 'video/x-m4v'
};

/** Extension whitelist on http(s) URLs only; query strings and fragments never take part. */
export function mediaUrl(value: string): { kind: MediaKind; contentType: string } | null {
  if (!/^https?:\/\//i.test(value)) return null;
  let pathname: string;
  try {
    pathname = new URL(value).pathname;
  } catch {
    return null;
  }
  const extension = pathname.includes('.') ? pathname.split('.').pop()!.toLowerCase() : '';
  if (imageExtensions[extension]) return { kind: 'image', contentType: imageExtensions[extension] };
  if (videoExtensions[extension]) return { kind: 'video', contentType: videoExtensions[extension] };
  return null;
}

// Snapshots and clipboard graphs can outlive the catalog that produced them.
const builtinKinds: Record<string, GenerationModel['kind']> = {
  'image.generate': 'image',
  'video.generate': 'video',
  'speech.synthesize': 'speech',
  'audio.generate': 'audio'
};
export function generationKind(nodeType?: string, definition?: Catalog['node_types'][number]) {
  if (definition?.media_kind) return definition.media_kind;
  if (nodeType && Object.hasOwn(builtinKinds, nodeType)) return builtinKinds[nodeType];
  const marker = definition?.output_schema?.properties?.attachment_id?.['x-ainp-media'];
  if (definition?.config_schema.properties?.arguments && marker && marker !== 'file') return marker;
  return null;
}
export function mediaNodeKind(nodeType?: string, definition?: Catalog['node_types'][number]): MediaKind | null {
  const marker = definition?.output_schema?.properties?.attachment_id?.['x-ainp-media'];
  if (marker && marker !== 'file') return marker;
  const kind = generationKind(nodeType, definition);
  return kind === 'speech' ? 'audio' : kind;
}

const attachmentIdPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** Prefer a stored attachment and measured MIME over a URL suffix, including in end mappings and arrays. */
export function rowMedia(
  value: unknown,
  key: string,
  nodeType?: string,
  schema?: Schema | null,
  parent?: Record<string, unknown>
): SnapshotMedia | null {
  if (typeof value !== 'string' || key === 'original_url') return null;
  const mime = parent?.mime_type ?? parent?.mime;
  const contentType =
    typeof mime === 'string' && /^(image|video|audio)\/[a-z0-9.+-]+$/i.test(mime) ? mime.toLowerCase() : '';
  const category = contentType.split('/')[0] || parent?.media_type;
  const inferred =
    category === 'image' || category === 'video' || category === 'audio' ? category : mediaNodeKind(nodeType);
  const declared = schema?.['x-ainp-media'];
  const marked = declared === 'image' || declared === 'video' || declared === 'audio' ? declared : null;
  const kind = marked ?? (key === 'attachment_id' || key === 'url' ? inferred : null);
  if (kind && attachmentIdPattern.test(value)) {
    const revision = key === 'attachment_id' && typeof parent?.revision === 'string' ? parent.revision : undefined;
    return {
      kind,
      attachmentId: value,
      ...(revision ? { revision } : {}),
      contentType: contentType || `${kind}/*`
    };
  }
  if (
    kind &&
    key === 'url' &&
    typeof parent?.attachment_id === 'string' &&
    attachmentIdPattern.test(parent.attachment_id)
  )
    return null;
  const direct = mediaUrl(value);
  if (kind && /^https?:\/\//i.test(value)) {
    return { kind, url: value, contentType: contentType || (direct?.kind === kind ? direct.contentType : `${kind}/*`) };
  }
  return direct ? { ...direct, url: value } : null;
}

/** Adapt a plain media URL to the shared attachment viewer descriptor; no second viewer is built. */
export function mediaPreviewSource(media: MediaValue, name: string): AttachmentUrlSource {
  return { url: media.url, name, contentType: media.contentType };
}
