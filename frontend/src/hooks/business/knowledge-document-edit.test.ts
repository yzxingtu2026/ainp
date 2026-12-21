// @vitest-environment happy-dom

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { prepareAttachmentDownload, prepareAttachmentUpload, updateKnowledgeDocument } from '@/service/api';
import { getAttachmentTransferBlob, putAttachmentTransfer } from '@/service/attachment/transfer';
import { ATTACHMENT_PREVIEW_TEXT_MAX_BYTES } from '@/constants/attachment';
import {
  KnowledgeDocumentContentError,
  knowledgeDocumentEditKind,
  loadKnowledgeDocumentContent,
  saveKnowledgeDocumentContent
} from './knowledge-document-edit';

vi.mock('@/service/api', () => ({
  fetchAttachment: vi.fn(),
  prepareAttachmentDownload: vi.fn(),
  prepareAttachmentUpload: vi.fn(),
  updateKnowledgeDocument: vi.fn()
}));

vi.mock('@/service/attachment/transfer', () => ({
  getAttachmentTransferBlob: vi.fn(),
  putAttachmentTransfer: vi.fn()
}));

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

vi.mock('@/service/request', () => ({
  getRequestErrorMessage: (_error: unknown, fallback: string) => fallback,
  getStandaloneErrorMessage: (_error: unknown, fallback: string) => fallback
}));

const mockedPrepareDownload = vi.mocked(prepareAttachmentDownload);
const mockedPrepareUpload = vi.mocked(prepareAttachmentUpload);
const mockedUpdateDocument = vi.mocked(updateKnowledgeDocument);
const mockedTransferBlob = vi.mocked(getAttachmentTransferBlob);
const mockedPutTransfer = vi.mocked(putAttachmentTransfer);

function document(overrides: Partial<Api.AI.KnowledgeDocument> = {}): Api.AI.KnowledgeDocument {
  return {
    id: 'doc-1',
    knowledge_base_id: 'kb-1',
    attachment_id: 'att-1',
    source_revision: 'sha',
    content_type: 'text/markdown',
    original_name: 'guide.md',
    ingestion_status: 'ready',
    revision: 3,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...overrides
  };
}

function attachmentItem(id: string, contentType: string): Api.Attachment.Item {
  return {
    id,
    original_name: `file.${contentType === 'text/markdown' ? 'md' : 'txt'}`,
    content_type: contentType,
    size: 10,
    status: 'ready',
    uploader_id: 'user-1',
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z'
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  mockedPrepareDownload.mockImplementation(
    async id =>
      ({
        data: {
          attachment: attachmentItem(id, 'text/plain'),
          download_url: `/transfer/${id}`,
          token: `token-${id}`,
          expires_at: '2026-12-01T00:01:00Z',
          method: 'GET'
        },
        error: null
      }) as Awaited<ReturnType<typeof prepareAttachmentDownload>>
  );
  mockedTransferBlob.mockResolvedValue(new Blob(['# hello']));
  mockedPrepareUpload.mockImplementation(
    async payload =>
      ({
        data: {
          attachment: { ...attachmentItem('att-new', payload.content_type), status: 'pending' },
          upload_url: '/transfer/att-new',
          token: 'token-att-new',
          expires_at: '2026-12-01T00:01:00Z',
          method: 'PUT'
        },
        error: null
      }) as Awaited<ReturnType<typeof prepareAttachmentUpload>>
  );
  mockedPutTransfer.mockImplementation(async options => ({
    ...attachmentItem('att-new', options.contentType || 'text/plain'),
    status: 'ready'
  }));
  mockedUpdateDocument.mockImplementation(
    async id =>
      ({
        data: document({ id, ingestion_status: 'pending', revision: 4 }),
        error: null
      }) as Awaited<ReturnType<typeof updateKnowledgeDocument>>
  );
});

describe('knowledge document edit entry matrix', () => {
  it('accepts txt/md by MIME and by extension fallback for octet-stream', () => {
    expect(knowledgeDocumentEditKind(document({ content_type: 'text/plain', original_name: 'a.txt' }))).toBe('text');
    expect(knowledgeDocumentEditKind(document({ content_type: 'text/markdown', original_name: 'a.md' }))).toBe(
      'markdown'
    );
    expect(
      knowledgeDocumentEditKind(document({ content_type: 'application/octet-stream', original_name: 'a.txt' }))
    ).toBe('text');
    expect(
      knowledgeDocumentEditKind(document({ content_type: 'application/octet-stream', original_name: 'a.MD' }))
    ).toBe('markdown');
  });

  it('rejects office/pdf/image and unknown formats', () => {
    expect(knowledgeDocumentEditKind(document({ content_type: 'application/pdf', original_name: 'a.pdf' }))).toBeNull();
    expect(
      knowledgeDocumentEditKind(
        document({
          content_type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
          original_name: 'a.docx'
        })
      )
    ).toBeNull();
    expect(knowledgeDocumentEditKind(document({ content_type: 'image/png', original_name: 'a.png' }))).toBeNull();
    expect(
      knowledgeDocumentEditKind(document({ content_type: 'application/octet-stream', original_name: 'a.bin' }))
    ).toBeNull();
  });
});

describe('loadKnowledgeDocumentContent', () => {
  it('downloads via the authorized transfer flow and decodes UTF-8 byte-faithfully', async () => {
    const text = '第一行\r\n- 项目 & 符号\n\n尾行';
    mockedTransferBlob.mockResolvedValue(new Blob([text]));
    const result = await loadKnowledgeDocumentContent(document());
    expect(result).toEqual({ kind: 'markdown', text });
    expect(mockedPrepareDownload).toHaveBeenCalledWith('att-1', expect.objectContaining({ errorMode: 'custom' }));
    expect(mockedTransferBlob).toHaveBeenCalledWith(
      expect.objectContaining({ downloadUrl: '/transfer/att-1', transferToken: 'token-att-1' })
    );
  });

  it('refuses editing beyond the 2MiB text guard', async () => {
    mockedTransferBlob.mockResolvedValue(new Blob([new Uint8Array(ATTACHMENT_PREVIEW_TEXT_MAX_BYTES + 1)]));
    const error = await loadKnowledgeDocumentContent(document()).catch((err: unknown) => err);
    expect(error).toBeInstanceOf(KnowledgeDocumentContentError);
    expect((error as KnowledgeDocumentContentError).reason).toBe('too-large');
  });

  it('falls back to download for invalid UTF-8 bytes', async () => {
    mockedTransferBlob.mockResolvedValue(new Blob([new Uint8Array([0xff, 0xfe, 0x00])]));
    const error = await loadKnowledgeDocumentContent(document()).catch((err: unknown) => err);
    expect(error).toBeInstanceOf(KnowledgeDocumentContentError);
    expect((error as KnowledgeDocumentContentError).reason).toBe('decode-failed');
  });

  it('rejects unsupported formats without downloading', async () => {
    const error = await loadKnowledgeDocumentContent(
      document({ content_type: 'application/pdf', original_name: 'a.pdf' })
    ).catch((err: unknown) => err);
    expect(error).toBeInstanceOf(KnowledgeDocumentContentError);
    expect((error as KnowledgeDocumentContentError).reason).toBe('unsupported');
    expect(mockedPrepareDownload).not.toHaveBeenCalled();
  });

  it('allows empty content', async () => {
    mockedTransferBlob.mockResolvedValue(new Blob([]));
    const result = await loadKnowledgeDocumentContent(document({ content_type: 'text/plain', original_name: 'a.txt' }));
    expect(result).toEqual({ kind: 'text', text: '' });
  });
});

describe('saveKnowledgeDocumentContent orchestration', () => {
  it('runs prepare → raw PUT → UpdateDocument in order with the original name and MIME', async () => {
    const text = '# 新标题\n\n新增段落';
    const updated = await saveKnowledgeDocumentContent({
      id: 'doc-1',
      revision: 3,
      originalName: 'guide.md',
      kind: 'markdown',
      text
    });
    expect(updated.ingestion_status).toBe('pending');
    expect(mockedPrepareUpload).toHaveBeenCalledWith(
      { original_name: 'guide.md', content_type: 'text/markdown', size: new Blob([text]).size },
      { errorMode: 'custom' }
    );
    const putOptions = mockedPutTransfer.mock.calls[0][0];
    expect(putOptions.uploadUrl).toBe('/transfer/att-new');
    expect(putOptions.transferToken).toBe('token-att-new');
    expect(putOptions.contentType).toBe('text/markdown');
    expect(await (putOptions.file as Blob).text()).toBe(text);
    expect(mockedUpdateDocument).toHaveBeenCalledWith('doc-1', 'att-new', 3, { errorMode: 'custom' });
    const order = [
      mockedPrepareUpload.mock.invocationCallOrder[0],
      mockedPutTransfer.mock.invocationCallOrder[0],
      mockedUpdateDocument.mock.invocationCallOrder[0]
    ];
    expect(order).toEqual([...order].sort((left, right) => left - right));
  });

  it('keeps txt as text/plain without markdown rewriting', async () => {
    const text = '纯文本 *星号* # 井号\n第二行';
    await saveKnowledgeDocumentContent({
      id: 'doc-2',
      revision: 7,
      originalName: 'notes.txt',
      kind: 'text',
      text
    });
    expect(mockedPrepareUpload).toHaveBeenCalledWith(
      { original_name: 'notes.txt', content_type: 'text/plain', size: new Blob([text]).size },
      { errorMode: 'custom' }
    );
    const putOptions = mockedPutTransfer.mock.calls[0][0];
    expect(putOptions.contentType).toBe('text/plain');
    expect(await (putOptions.file as Blob).text()).toBe(text);
    expect(mockedUpdateDocument).toHaveBeenCalledWith('doc-2', 'att-new', 7, { errorMode: 'custom' });
  });

  it('supports saving empty content with size 0', async () => {
    await saveKnowledgeDocumentContent({
      id: 'doc-3',
      revision: 1,
      originalName: 'empty.txt',
      kind: 'text',
      text: ''
    });
    expect(mockedPrepareUpload).toHaveBeenCalledWith(
      { original_name: 'empty.txt', content_type: 'text/plain', size: 0 },
      { errorMode: 'custom' }
    );
    expect(mockedUpdateDocument).toHaveBeenCalledWith('doc-3', 'att-new', 1, { errorMode: 'custom' });
  });

  it('stops before transfer when prepare fails', async () => {
    mockedPrepareUpload.mockResolvedValue({ data: null, error: {} } as unknown as Awaited<
      ReturnType<typeof prepareAttachmentUpload>
    >);
    await expect(
      saveKnowledgeDocumentContent({ id: 'doc-1', revision: 3, originalName: 'guide.md', kind: 'markdown', text: 'x' })
    ).rejects.toThrow('page.knowledge.editSaveFailed');
    expect(mockedPutTransfer).not.toHaveBeenCalled();
    expect(mockedUpdateDocument).not.toHaveBeenCalled();
  });

  it('rethrows the UpdateDocument error untouched so callers can detect revision conflicts', async () => {
    const conflict = { isAxiosError: true, response: { data: { code: 40004 } } };
    mockedUpdateDocument.mockResolvedValue({ data: null, error: conflict } as unknown as Awaited<
      ReturnType<typeof updateKnowledgeDocument>
    >);
    const error = await saveKnowledgeDocumentContent({
      id: 'doc-1',
      revision: 3,
      originalName: 'guide.md',
      kind: 'markdown',
      text: 'x'
    }).catch((err: unknown) => err);
    expect(error).toBe(conflict);
    expect(mockedPutTransfer).toHaveBeenCalledTimes(1);
  });
});
