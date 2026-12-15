import type { AttachmentUrlSource } from '@/hooks/business/attachment';
import type { Schema } from './graph';

export type MediaKind = 'image' | 'video';
export interface MediaValue {
  kind: MediaKind;
  url: string;
  contentType: string;
}

/** 附件 ID 媒体：工作流生成节点输出 attachment_id，缩略与查看走统一附件链路。 */
export interface MediaAttachmentValue {
  kind: MediaKind;
  attachmentId: string;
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

/** Node types whose `url` output field is media even without a whitelisted extension. */
export function mediaNodeKind(nodeType?: string): MediaKind | null {
  if (nodeType === 'image.generate') return 'image';
  if (nodeType === 'video.generate') return 'video';
  return null;
}

const attachmentIdPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Media detection for a snapshot field: extension whitelist first, then the node's
 * `url` marker, then attachment-id outputs marked by schema (`x-ainp-media`) or by
 * the media node's own `attachment_id` field.
 */
export function rowMedia(value: unknown, key: string, nodeType?: string, schema?: Schema | null): SnapshotMedia | null {
  if (typeof value !== 'string') return null;
  const direct = mediaUrl(value);
  if (direct) return { ...direct, url: value };
  const kind = mediaNodeKind(nodeType);
  if (kind && key === 'url' && /^https?:\/\//i.test(value))
    return { kind, url: value, contentType: kind === 'image' ? 'image/*' : 'video/*' };
  if (attachmentIdPattern.test(value)) {
    const marked = schema?.['x-ainp-media'] ?? (key === 'attachment_id' ? kind : null);
    if (marked === 'image' || marked === 'video')
      return { kind: marked, attachmentId: value, contentType: marked === 'image' ? 'image/*' : 'video/*' };
  }
  return null;
}

/** Adapt a plain media URL to the shared attachment viewer descriptor; no second viewer is built. */
export function mediaPreviewSource(media: MediaValue, name: string): AttachmentUrlSource {
  return { url: media.url, name, contentType: media.contentType };
}
