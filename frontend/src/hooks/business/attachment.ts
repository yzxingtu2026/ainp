import { computed, onBeforeUnmount, reactive, ref, watch, type Ref } from 'vue';
import { fetchAttachment, prepareAttachmentDownload } from '@/service/api';
import { getAttachmentTransferBlob } from '@/service/attachment/transfer';
import { ATTACHMENT_PREVIEW_OFFICE_MAX_BYTES, ATTACHMENT_PREVIEW_TEXT_MAX_BYTES } from '@/constants/attachment';
import { $t } from '@/locales';
import { getRequestErrorMessage, getStandaloneErrorMessage } from '@/service/request';

export type AttachmentDownloadVariant = Api.Attachment.DownloadVariant;
export type AttachmentPreviewKind =
  | 'image'
  | 'pdf'
  | 'video'
  | 'audio'
  | 'text'
  | 'markdown'
  | 'docx'
  | 'xlsx'
  | 'unsupported';
export type AttachmentPreviewState =
  | 'idle'
  | 'loading'
  | 'ready'
  | 'error'
  | 'not-ready'
  | 'too-large'
  | 'unsupported'
  | 'decode-failed';

/** 纯 URL 预览描述符：工作流媒体字段等没有附件实体的来源，经适配后复用同一查看器。 */
export interface AttachmentUrlSource {
  url: string;
  name: string;
  contentType: string;
}

/** 业务行预览描述符：调用方已持有授权元数据（如知识库文档行），跳过附件详情直接走授权下载流。 */
export interface AttachmentPreviewDescriptor {
  id: string;
  name: string;
  contentType: string;
  size?: number;
  revision?: string;
}

export function isAttachmentUrlSource(
  input: string | Api.Attachment.Item | AttachmentUrlSource | AttachmentPreviewDescriptor
): input is AttachmentUrlSource {
  return typeof input === 'object' && 'url' in input;
}

export function isAttachmentPreviewDescriptor(
  input: string | Api.Attachment.Item | AttachmentUrlSource | AttachmentPreviewDescriptor
): input is AttachmentPreviewDescriptor {
  return typeof input === 'object' && 'id' in input && 'name' in input && !('url' in input);
}

/** Blob 预览会完整占用浏览器内存；更大的附件只允许显式下载。 */
export const ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES = 50 * 1024 * 1024;

const DOCX_MIME = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
const XLSX_MIME = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';

/** MIME 优先、扩展名兜底（.md/.txt/.docx/.xlsx 常被上传为 octet-stream）；老版 office/pptx/压缩包保持下载兜底。 */
export function attachmentPreviewKind(contentType: string, fileName = ''): AttachmentPreviewKind {
  const normalized = contentType.trim().toLowerCase();
  if (normalized.startsWith('image/')) return 'image';
  if (normalized === 'application/pdf') return 'pdf';
  if (normalized.startsWith('video/')) return 'video';
  if (normalized.startsWith('audio/')) return 'audio';
  if (normalized === 'text/plain') return 'text';
  if (normalized === 'text/markdown') return 'markdown';
  if (normalized === DOCX_MIME) return 'docx';
  if (normalized === XLSX_MIME) return 'xlsx';
  const dotIndex = fileName.lastIndexOf('.');
  const extension = dotIndex >= 0 ? fileName.slice(dotIndex + 1).toLowerCase() : '';
  if (extension === 'txt') return 'text';
  if (extension === 'md' || extension === 'markdown') return 'markdown';
  if (extension === 'docx') return 'docx';
  if (extension === 'xlsx') return 'xlsx';
  return 'unsupported';
}

/** 各预览类型的整份下载上限：office/pdf 解析进内存限 20 MiB，其余沿用 50 MiB Blob 上限（文本另有截断阈值）。 */
export function attachmentPreviewKindMaxBytes(kind: AttachmentPreviewKind): number {
  if (kind === 'docx' || kind === 'xlsx' || kind === 'pdf') return ATTACHMENT_PREVIEW_OFFICE_MAX_BYTES;
  return ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES;
}

export function canPreviewAttachment(
  item: Pick<Api.Attachment.Item, 'content_type' | 'status'> & { original_name?: string }
): boolean {
  return item.status === 'ready' && attachmentPreviewKind(item.content_type, item.original_name) !== 'unsupported';
}

/** 下载准备 → 短时 URL 拉流；不缓存 token。 */
export async function downloadAttachmentById(
  id: string,
  options?: { variant?: AttachmentDownloadVariant; signal?: AbortSignal; revision?: string }
): Promise<{ blob: Blob; name: string; contentType: string; variant: AttachmentDownloadVariant }> {
  const variant = options?.variant || 'original';
  const { data, error } = await prepareAttachmentDownload(id, {
    variant,
    errorMode: 'custom',
    signal: options?.signal
  });
  if (error || !data) {
    throw new Error(getRequestErrorMessage(error, $t('page.attachment.downloadFailed')));
  }
  if (options?.revision && (data.attachment.id !== id || data.attachment.sha256 !== options.revision)) {
    throw new Error($t('page.attachment.previewUnavailable'));
  }
  const transferToken = data.token;
  const downloadUrl = data.download_url || `/api/v1/attachments/transfer/${data.attachment.id}`;
  const blob = await getAttachmentTransferBlob({ downloadUrl, transferToken, signal: options?.signal });
  return {
    blob,
    name: data.attachment.original_name,
    contentType: data.attachment.content_type,
    variant
  };
}

/**
 * 宫格缩略图加载：仅在 thumb_status === 'ready' 时请求 variant=thumb。
 * 未就绪/失败/跳过时不拉原图（避免宫格撑爆带宽）；调用方显示类型图标占位。
 * 业务大图预览请用 downloadAttachmentById({ variant: 'original' })。
 */
export async function loadAttachmentPreviewBlob(
  id: string,
  options?: {
    preferThumb?: boolean;
    thumbStatus?: Api.Attachment.Item['thumb_status'];
    signal?: AbortSignal;
  }
): Promise<{ blob: Blob; name: string; contentType: string; variant: AttachmentDownloadVariant } | null> {
  const preferThumb = options?.preferThumb !== false;
  const canTryThumb = preferThumb && options?.thumbStatus === 'ready';

  if (!canTryThumb) {
    return null;
  }

  return downloadAttachmentById(id, { variant: 'thumb', signal: options?.signal });
}

export function triggerBrowserDownload(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename || 'download';
  anchor.click();
  URL.revokeObjectURL(url);
}

export function useAttachmentPreview(options?: { maxBlobSizeBytes?: number }) {
  const objectUrl = ref<string | null>(null);
  const previewBlob = ref<Blob | null>(null);
  const previewBuffer = ref<ArrayBuffer | null>(null);
  const previewText = ref<string | null>(null);
  const previewTextTruncated = ref(false);
  const previewName = ref('');
  const previewType = ref('');
  const previewSize = ref(0);
  const previewSizeLimit = ref(ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES);
  const previewKind = ref<AttachmentPreviewKind>('unsupported');
  const state = ref<AttachmentPreviewState>('idle');
  const loading = ref(false);
  const error = ref('');
  let abort: AbortController | null = null;
  let requestVersion = 0;

  const visible = computed(() => Boolean(objectUrl.value));

  function clearObjectUrl() {
    if (objectUrl.value) {
      URL.revokeObjectURL(objectUrl.value);
      objectUrl.value = null;
    }
    previewBlob.value = null;
    previewBuffer.value = null;
    previewText.value = null;
    previewTextTruncated.value = false;
  }

  async function open(input: string | Api.Attachment.Item | AttachmentUrlSource | AttachmentPreviewDescriptor) {
    close();
    const version = requestVersion;
    loading.value = true;
    state.value = 'loading';
    error.value = '';
    const controller = new AbortController();
    abort = controller;
    try {
      if (isAttachmentUrlSource(input)) {
        previewName.value = input.name;
        previewType.value = input.contentType;
        previewKind.value = attachmentPreviewKind(input.contentType, input.name);
        if (previewKind.value !== 'image' && previewKind.value !== 'video') {
          state.value = 'unsupported';
          return;
        }
        const response = await fetch(input.url, { signal: controller.signal });
        if (!response.ok) throw new Error($t('page.attachment.previewFailed'));
        const blob = await response.blob();
        if (version !== requestVersion || controller.signal.aborted) return;
        previewSize.value = blob.size;
        if (blob.size > (options?.maxBlobSizeBytes ?? ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES)) {
          state.value = 'too-large';
          return;
        }
        const responseType = response.headers.get('content-type') || '';
        const responseKind = attachmentPreviewKind(responseType, input.name);
        previewType.value = responseKind === 'image' || responseKind === 'video' ? responseType : input.contentType;
        previewKind.value = attachmentPreviewKind(previewType.value, previewName.value);
        previewBlob.value = blob;
        objectUrl.value = URL.createObjectURL(blob);
        state.value = previewKind.value === 'unsupported' ? 'unsupported' : 'ready';
        return;
      }
      let item: Api.Attachment.Item;
      if (typeof input === 'string') {
        const { data, error: requestError } = await fetchAttachment(input, {
          errorMode: 'custom',
          signal: controller.signal
        });
        if (requestError || !data) {
          throw new Error(getRequestErrorMessage(requestError, $t('page.attachment.previewFailed')));
        }
        item = data;
      } else if (isAttachmentPreviewDescriptor(input)) {
        item = {
          id: input.id,
          original_name: input.name,
          content_type: input.contentType,
          size: input.size ?? 0,
          status: 'ready',
          uploader_id: '',
          created_at: '',
          updated_at: ''
        };
      } else {
        item = input;
      }
      if (version !== requestVersion || controller.signal.aborted) return;

      previewName.value = item.original_name;
      previewType.value = item.content_type;
      previewSize.value = item.size;
      previewKind.value = attachmentPreviewKind(item.content_type, item.original_name);

      if (item.status !== 'ready') {
        state.value = 'not-ready';
        return;
      }
      if (previewKind.value === 'unsupported') {
        state.value = 'unsupported';
        return;
      }
      previewSizeLimit.value = options?.maxBlobSizeBytes ?? attachmentPreviewKindMaxBytes(previewKind.value);
      if (item.size > previewSizeLimit.value) {
        state.value = 'too-large';
        return;
      }

      // 详情预览用原文件；宫格另走 useAttachmentGridThumbs。
      const result = await downloadAttachmentById(item.id, {
        variant: 'original',
        revision: typeof input !== 'string' && isAttachmentPreviewDescriptor(input) ? input.revision : undefined,
        signal: controller.signal
      });
      if (version !== requestVersion || controller.signal.aborted) return;
      previewName.value = result.name || item.original_name;
      previewType.value = result.contentType || item.content_type;
      previewKind.value = attachmentPreviewKind(previewType.value, previewName.value);
      previewSize.value = result.blob.size || item.size;
      if (previewKind.value === 'unsupported') {
        state.value = 'unsupported';
        return;
      }
      previewSizeLimit.value = options?.maxBlobSizeBytes ?? attachmentPreviewKindMaxBytes(previewKind.value);
      // 描述符来源可能缺 size；下载后按真实字节数复核守卫。
      if (previewSize.value > previewSizeLimit.value) {
        state.value = 'too-large';
        return;
      }
      if (previewKind.value === 'text' || previewKind.value === 'markdown') {
        const buffer = await result.blob.arrayBuffer();
        if (version !== requestVersion || controller.signal.aborted) return;
        const truncated = result.blob.size > ATTACHMENT_PREVIEW_TEXT_MAX_BYTES;
        const bytes = truncated ? new Uint8Array(buffer, 0, ATTACHMENT_PREVIEW_TEXT_MAX_BYTES) : new Uint8Array(buffer);
        let text: string;
        try {
          text = new TextDecoder('utf-8', { fatal: true }).decode(bytes, { stream: truncated });
        } catch {
          previewBlob.value = result.blob;
          state.value = 'decode-failed';
          return;
        }
        previewText.value = text;
        previewTextTruncated.value = truncated;
      } else if (previewKind.value === 'docx' || previewKind.value === 'xlsx' || previewKind.value === 'pdf') {
        const buffer = await result.blob.arrayBuffer();
        if (version !== requestVersion || controller.signal.aborted) return;
        previewBuffer.value = buffer;
      }
      previewBlob.value = result.blob;
      objectUrl.value = URL.createObjectURL(result.blob);
      state.value = 'ready';
    } catch (err) {
      if (version !== requestVersion || controller.signal.aborted) return;
      error.value = getStandaloneErrorMessage(err, $t('page.attachment.downloadFailed'));
      state.value = 'error';
    } finally {
      if (version === requestVersion) {
        loading.value = false;
        if (abort === controller) abort = null;
      }
    }
  }

  function close() {
    requestVersion += 1;
    abort?.abort();
    abort = null;
    clearObjectUrl();
    previewName.value = '';
    previewType.value = '';
    previewSize.value = 0;
    previewSizeLimit.value = ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES;
    previewKind.value = 'unsupported';
    state.value = 'idle';
    loading.value = false;
    error.value = '';
  }

  onBeforeUnmount(close);

  return {
    objectUrl,
    previewBlob,
    previewBuffer,
    previewText,
    previewTextTruncated,
    previewName,
    previewType,
    previewSize,
    previewSizeLimit,
    previewKind,
    state,
    loading,
    error,
    visible,
    open,
    close
  };
}

/** 宫格缩略图缓存：并发限制 + Object URL 回收。 */
export function useAttachmentGridThumbs(
  items: Ref<Api.Attachment.Item[]>,
  options?: { concurrency?: number; enabled?: Ref<boolean> }
) {
  const concurrency = options?.concurrency ?? 3;
  const urls = reactive<Record<string, string>>({});
  const loadingIds = reactive<Record<string, boolean>>({});
  const failedIds = reactive<Record<string, boolean>>({});
  const aborts = new Map<string, AbortController>();
  let queue: string[] = [];
  let active = 0;
  let disposed = false;

  function revokeAll() {
    for (const [, ctrl] of aborts) ctrl.abort();
    aborts.clear();
    queue = [];
    active = 0;
    Object.keys(urls).forEach(id => {
      URL.revokeObjectURL(urls[id]);
      delete urls[id];
    });
    Object.keys(loadingIds).forEach(id => delete loadingIds[id]);
    Object.keys(failedIds).forEach(id => delete failedIds[id]);
  }

  function pump() {
    if (disposed) return;
    while (active < concurrency && queue.length) {
      const id = queue.shift()!;
      const item = items.value.find(row => row.id === id);
      if (!item || urls[id] || failedIds[id]) continue;
      if (!isImageContentType(item.content_type) && !isVideoContentType(item.content_type)) continue;
      // 仅 thumb ready 时加载；pending/failed/skipped/缺省走占位
      if (item.thumb_status !== 'ready') continue;

      active += 1;
      loadingIds[id] = true;
      const ctrl = new AbortController();
      aborts.set(id, ctrl);

      loadAttachmentPreviewBlob(id, {
        preferThumb: true,
        thumbStatus: item.thumb_status,
        signal: ctrl.signal
      })
        .then(result => {
          if (disposed || ctrl.signal.aborted || !result) {
            return;
          }
          if (urls[id]) URL.revokeObjectURL(urls[id]);
          urls[id] = URL.createObjectURL(result.blob);
          delete failedIds[id];
        })
        .catch(() => {
          if (!ctrl.signal.aborted) failedIds[id] = true;
        })
        .finally(() => {
          aborts.delete(id);
          delete loadingIds[id];
          active -= 1;
          pump();
        });
    }
  }

  function enqueueVisible() {
    if (disposed) return;
    if (options?.enabled && !options.enabled.value) return;
    const wanted = new Set(
      items.value
        .filter(
          item =>
            (isImageContentType(item.content_type) || isVideoContentType(item.content_type)) &&
            item.thumb_status === 'ready'
        )
        .map(item => item.id)
    );
    // 回收已不在列表中的 URL
    Object.keys(urls).forEach(id => {
      if (!wanted.has(id)) {
        URL.revokeObjectURL(urls[id]);
        delete urls[id];
      }
    });
    for (const id of wanted) {
      if (urls[id] || loadingIds[id] || failedIds[id] || queue.includes(id) || aborts.has(id)) continue;
      queue.push(id);
    }
    pump();
  }

  function retry(id: string) {
    delete failedIds[id];
    if (urls[id]) {
      URL.revokeObjectURL(urls[id]);
      delete urls[id];
    }
    enqueueVisible();
  }

  watch([items, () => options?.enabled?.value], () => enqueueVisible(), { immediate: true, deep: true });

  onBeforeUnmount(() => {
    disposed = true;
    revokeAll();
  });

  return { urls, loadingIds, failedIds, retry, clear: revokeAll, refresh: enqueueVisible };
}

export function isImageContentType(contentType: string): boolean {
  return contentType.toLowerCase().startsWith('image/');
}

export function isVideoContentType(contentType: string): boolean {
  return contentType.toLowerCase().startsWith('video/');
}

export function attachmentTypeIcon(contentType: string, fileName = ''): string {
  const kind = attachmentPreviewKind(contentType, fileName);
  if (kind === 'image') return 'mdi:image-outline';
  if (kind === 'video') return 'mdi:video-outline';
  if (kind === 'audio') return 'mdi:music-note-outline';
  if (kind === 'pdf') return 'mdi:file-pdf-box';
  if (kind === 'docx') return 'mdi:file-word-outline';
  if (kind === 'xlsx') return 'mdi:file-excel-outline';
  if (kind === 'text') return 'mdi:file-document-outline';
  if (kind === 'markdown') return 'mdi:language-markdown-outline';
  const normalized = contentType.toLowerCase();
  const extension = fileName.slice(fileName.lastIndexOf('.') + 1).toLowerCase();
  if (
    normalized.includes('presentation') ||
    normalized.includes('powerpoint') ||
    extension === 'pptx' ||
    extension === 'ppt'
  )
    return 'mdi:file-powerpoint-outline';
  if (normalized.includes('msword') || extension === 'doc') return 'mdi:file-word-outline';
  if (normalized.includes('ms-excel') || extension === 'xls') return 'mdi:file-excel-outline';
  if (normalized.includes('zip')) return 'mdi:folder-zip-outline';
  return 'mdi:file-outline';
}

export function formatFileSize(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}
