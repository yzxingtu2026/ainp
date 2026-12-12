import type { AttachmentUrlSource } from '@/hooks/business/attachment';

export type MediaKind = 'image' | 'video';
export interface MediaValue {
  kind: MediaKind;
  url: string;
  contentType: string;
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

/** Media detection for a snapshot field: extension whitelist first, then the node's schema marker. */
export function rowMedia(value: unknown, key: string, nodeType?: string): MediaValue | null {
  if (typeof value !== 'string') return null;
  const direct = mediaUrl(value);
  if (direct) return { ...direct, url: value };
  const kind = mediaNodeKind(nodeType);
  if (kind && key === 'url' && /^https?:\/\//i.test(value))
    return { kind, url: value, contentType: kind === 'image' ? 'image/*' : 'video/*' };
  return null;
}

/** Adapt a plain media URL to the shared attachment viewer descriptor; no second viewer is built. */
export function mediaPreviewSource(media: MediaValue, name: string): AttachmentUrlSource {
  return { url: media.url, name, contentType: media.contentType };
}
