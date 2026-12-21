import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { findAttachmentPreviewViolations } from './check-attachment-preview.mjs';

const COMPONENT =
  'useAttachmentPreview noopener,noreferrer @wheel.prevent="zoomImage" <img /> <video /> <audio /> <pre ' +
  'defineAsyncComponent @vue-office/docx @vue-office/excel @vue-office/pdf markdown-renderer.vue previewRenderFailed';
const HOOK =
  "normalized === 'application/pdf' ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES ATTACHMENT_PREVIEW_TEXT_MAX_BYTES " +
  "ATTACHMENT_PREVIEW_OFFICE_MAX_BYTES 'decode-failed' previewKind.value !== 'image' && previewKind.value !== 'video'";
const CONSUMERS = [
  'src/components/common/attachment-list.vue',
  'src/views/system/attachments/index.vue',
  'src/views/ai/knowledge/index.vue'
];

function writeFixture(root, relativePath, content) {
  const target = path.join(root, relativePath);
  fs.mkdirSync(path.dirname(target), { recursive: true });
  fs.writeFileSync(target, content);
}

function setupBaseline(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'attachment-preview-check-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT);
  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK);
  for (const relativePath of CONSUMERS) writeFixture(root, relativePath, '<AttachmentPreview');
  return root;
}

test('unified dispatcher baseline passes without violations', t => {
  const root = setupBaseline(t);
  assert.deepEqual(findAttachmentPreviewViolations(root), []);
});

test('detects preview support and interaction regressions', t => {
  const root = setupBaseline(t);
  writeFixture(
    root,
    'src/components/common/attachment-preview.vue',
    'useAttachmentPreview icon="mdi:close" <img /> <video /> <audio /> <pre ' +
      'defineAsyncComponent @vue-office/docx @vue-office/excel @vue-office/pdf markdown-renderer.vue previewRenderFailed'
  );
  const violations = findAttachmentPreviewViolations(root);
  assert.ok(violations.some(item => item.includes('禁止重复添加 Modal 已内置的关闭按钮')));
  assert.ok(violations.some(item => item.includes('新窗口预览必须使用 noopener,noreferrer')));
  assert.ok(violations.some(item => item.includes('图片预览必须保留鼠标滚轮缩放')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replace('<audio />', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('audio 渲染分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replace('<video />', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('video 渲染分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replace('<img />', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('image 渲染分支')));
});

test('requires vue-office dispatch, async loading, and safe text rendering', t => {
  const root = setupBaseline(t);
  writeFixture(
    root,
    'src/components/common/attachment-preview.vue',
    `${COMPONENT} <iframe referrerpolicy="no-referrer" />`
  );
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('禁止 iframe 分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('@vue-office/pdf', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('@vue-office/pdf 渲染分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('@vue-office/docx', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('@vue-office/docx 渲染分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('@vue-office/excel', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('@vue-office/excel 渲染分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('defineAsyncComponent', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('按需异步加载')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('markdown-renderer.vue', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('复用 markdown-renderer.vue')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('<pre', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('等宽 pre 纯文本分支')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', `${COMPONENT} v-html`);
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('禁止 v-html')));

  writeFixture(root, 'src/components/common/attachment-preview.vue', COMPONENT.replaceAll('previewRenderFailed', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('渲染失败必须给出提示与下载兜底')));
});

test('requires hook guards for MIME, size limits, decode fallback, and URL fail-closed', t => {
  const root = setupBaseline(t);
  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK.replaceAll("normalized === 'application/pdf'", ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('PDF MIME 必须精确匹配')));

  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK.replaceAll('ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('Blob 预览必须声明大小上限')));

  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK.replaceAll('ATTACHMENT_PREVIEW_TEXT_MAX_BYTES', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('文本预览必须声明截断阈值')));

  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK.replaceAll('ATTACHMENT_PREVIEW_OFFICE_MAX_BYTES', ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('office/pdf 预览必须声明大小上限')));

  writeFixture(root, 'src/hooks/business/attachment.ts', HOOK.replaceAll("'decode-failed'", ''));
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('decode-failed')));

  writeFixture(
    root,
    'src/hooks/business/attachment.ts',
    HOOK.replaceAll("previewKind.value !== 'image' && previewKind.value !== 'video'", '')
  );
  assert.ok(findAttachmentPreviewViolations(root).some(item => item.includes('URL 来源必须 fail-closed')));
});

test('detects consumer bypass including the knowledge document entry', t => {
  const root = setupBaseline(t);
  writeFixture(root, 'src/components/common/attachment-list.vue', 'useAttachmentPreview <img');
  writeFixture(root, 'src/views/system/attachments/index.vue', 'AttachmentPreview <video');
  writeFixture(root, 'src/views/ai/knowledge/index.vue', 'useAttachmentPreview <iframe');

  const violations = findAttachmentPreviewViolations(root);
  assert.ok(violations.some(item => item.includes('attachment-list.vue 未复用')));
  assert.ok(violations.some(item => item.includes('attachment-list.vue 绕过 AttachmentPreview 直接使用 Hook')));
  assert.ok(violations.some(item => item.includes('attachment-list.vue 保留了局部 <img')));
  assert.ok(violations.some(item => item.includes('attachments/index.vue 未复用')));
  assert.ok(violations.some(item => item.includes('attachments/index.vue 保留了局部 <video')));
  assert.ok(violations.some(item => item.includes('knowledge/index.vue 未复用')));
  assert.ok(violations.some(item => item.includes('knowledge/index.vue 绕过 AttachmentPreview 直接使用 Hook')));
  assert.ok(violations.some(item => item.includes('knowledge/index.vue 保留了局部 <iframe')));
});
