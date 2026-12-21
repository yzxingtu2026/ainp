import { ATTACHMENT_PREVIEW_TEXT_MAX_BYTES } from '@/constants/attachment';
import { $t } from '@/locales';
import { prepareAttachmentUpload, updateKnowledgeDocument } from '@/service/api';
import { putAttachmentTransfer } from '@/service/attachment/transfer';
import { getRequestErrorMessage } from '@/service/request';
import { attachmentPreviewKind, downloadAttachmentById } from './attachment';

export type KnowledgeDocumentEditKind = 'text' | 'markdown';

export type KnowledgeDocumentContentFailure = 'unsupported' | 'too-large' | 'decode-failed';

export class KnowledgeDocumentContentError extends Error {
  readonly reason: KnowledgeDocumentContentFailure;

  constructor(reason: KnowledgeDocumentContentFailure, message: string) {
    super(message);
    this.name = 'KnowledgeDocumentContentError';
    this.reason = reason;
  }
}

/** 仅 txt/md 可在线编辑；判定复用统一预览器的 MIME 优先 + 扩展名兜底矩阵。 */
export function knowledgeDocumentEditKind(
  document: Pick<Api.AI.KnowledgeDocument, 'content_type' | 'original_name'>
): KnowledgeDocumentEditKind | null {
  const kind = attachmentPreviewKind(document.content_type, document.original_name);
  return kind === 'text' || kind === 'markdown' ? kind : null;
}

/** 经授权下载流拉取当前内容；>2MiB 拒绝进入编辑，非法 UTF-8 转下载兜底。 */
export async function loadKnowledgeDocumentContent(
  document: Pick<Api.AI.KnowledgeDocument, 'attachment_id' | 'content_type' | 'original_name'>,
  options?: { signal?: AbortSignal }
): Promise<{ kind: KnowledgeDocumentEditKind; text: string }> {
  const kind = knowledgeDocumentEditKind(document);
  if (!kind) {
    throw new KnowledgeDocumentContentError('unsupported', $t('page.knowledge.editUnsupported'));
  }
  const { blob } = await downloadAttachmentById(document.attachment_id, { signal: options?.signal });
  if (blob.size > ATTACHMENT_PREVIEW_TEXT_MAX_BYTES) {
    throw new KnowledgeDocumentContentError('too-large', $t('page.knowledge.editTooLarge'));
  }
  const buffer = await blob.arrayBuffer();
  let text: string;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(buffer);
  } catch {
    throw new KnowledgeDocumentContentError('decode-failed', $t('page.knowledge.editDecodeFailed'));
  }
  return { kind, text };
}

export interface KnowledgeDocumentSaveParams {
  id: string;
  revision: number;
  originalName: string;
  kind: KnowledgeDocumentEditKind;
  text: string;
  signal?: AbortSignal;
}

/**
 * 保存编排：编辑内容生成 Blob → 附件 prepare → raw PUT（完成即 ready）→ UpdateDocument。
 * UpdateDocument 失败时原样抛错（revision 冲突由调用方经 isRevisionConflictError 识别），
 * 未绑定新附件走既有附件清理策略。
 */
export async function saveKnowledgeDocumentContent(
  params: KnowledgeDocumentSaveParams
): Promise<Api.AI.KnowledgeDocument> {
  const contentType = params.kind === 'markdown' ? 'text/markdown' : 'text/plain';
  const blob = new Blob([params.text], { type: contentType });
  const { data, error } = await prepareAttachmentUpload(
    {
      original_name: params.originalName,
      content_type: contentType,
      size: blob.size
    },
    { errorMode: 'custom' }
  );
  if (error || !data) {
    throw new Error(getRequestErrorMessage(error, $t('page.knowledge.editSaveFailed')));
  }
  const uploadUrl = data.upload_url || `/api/v1/attachments/transfer/${data.attachment.id}`;
  const attachment = await putAttachmentTransfer({
    uploadUrl,
    transferToken: data.token,
    file: blob,
    contentType,
    signal: params.signal
  });
  const { data: updated, error: updateError } = await updateKnowledgeDocument(
    params.id,
    attachment.id,
    params.revision,
    {
      errorMode: 'custom'
    }
  );
  if (updateError || !updated) {
    throw updateError || new Error($t('page.knowledge.editSaveFailed'));
  }
  return updated;
}
