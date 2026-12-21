import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const DEFAULT_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export function findAttachmentPreviewViolations(root = DEFAULT_ROOT) {
  const violations = [];
  const read = relativePath => fs.readFileSync(path.join(root, relativePath), 'utf8');
  const component = read('src/components/common/attachment-preview.vue');
  const hook = read('src/hooks/business/attachment.ts');
  const consumers = [
    'src/components/common/attachment-list.vue',
    'src/views/system/attachments/index.vue',
    'src/views/ai/knowledge/index.vue'
  ];

  for (const [mime, tag] of [
    ['image', '<img'],
    ['audio', '<audio'],
    ['video', '<video']
  ]) {
    if (!component.includes(tag)) violations.push(`AttachmentPreview 缺少 ${mime} 渲染分支`);
  }
  if (!component.includes('useAttachmentPreview')) violations.push('AttachmentPreview 必须复用 useAttachmentPreview');
  if (!component.includes('noopener,noreferrer')) violations.push('新窗口预览必须使用 noopener,noreferrer');
  if (component.includes('icon="mdi:close"')) violations.push('AttachmentPreview 禁止重复添加 Modal 已内置的关闭按钮');
  if (!component.includes('@wheel.prevent="zoomImage"')) violations.push('图片预览必须保留鼠标滚轮缩放');
  if (component.includes('<iframe')) violations.push('PDF 预览必须走 @vue-office/pdf 受控渲染，禁止 iframe 分支');
  for (const pkg of ['@vue-office/docx', '@vue-office/excel', '@vue-office/pdf']) {
    if (!component.includes(pkg)) violations.push(`AttachmentPreview 缺少 ${pkg} 渲染分支`);
  }
  if (!component.includes('defineAsyncComponent')) violations.push('vue-office 组件必须按需异步加载，不进主 bundle');
  if (!component.includes('markdown-renderer.vue')) violations.push('Markdown 预览必须复用 markdown-renderer.vue');
  if (!component.includes('<pre')) violations.push('文本预览必须使用等宽 pre 纯文本分支');
  if (component.includes('v-html')) violations.push('AttachmentPreview 禁止 v-html 渲染附件内容');
  if (!component.includes('previewRenderFailed')) violations.push('渲染失败必须给出提示与下载兜底');
  if (!hook.includes("normalized === 'application/pdf'")) violations.push('PDF MIME 必须精确匹配 application/pdf');
  if (!hook.includes('ATTACHMENT_PREVIEW_MAX_BLOB_SIZE_BYTES')) violations.push('Blob 预览必须声明大小上限');
  if (!hook.includes('ATTACHMENT_PREVIEW_TEXT_MAX_BYTES')) violations.push('文本预览必须声明截断阈值');
  if (!hook.includes('ATTACHMENT_PREVIEW_OFFICE_MAX_BYTES')) violations.push('office/pdf 预览必须声明大小上限');
  if (!hook.includes("'decode-failed'")) violations.push('非法编码文本必须转下载兜底（decode-failed）');
  if (!hook.includes("previewKind.value !== 'image' && previewKind.value !== 'video'"))
    violations.push('URL 来源必须 fail-closed 只放行图片/视频');

  for (const relativePath of consumers) {
    const source = read(relativePath);
    if (!source.includes('<AttachmentPreview')) violations.push(`${relativePath} 未复用 AttachmentPreview`);
    if (source.includes('useAttachmentPreview'))
      violations.push(`${relativePath} 绕过 AttachmentPreview 直接使用 Hook`);
    for (const tag of ['<img', '<iframe', '<video', '<audio']) {
      if (source.includes(tag)) violations.push(`${relativePath} 保留了局部 ${tag} 预览分支`);
    }
  }

  return violations;
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  const violations = findAttachmentPreviewViolations();
  if (violations.length) {
    console.error(violations.map(item => `- ${item}`).join('\n'));
    process.exitCode = 1;
  } else {
    console.log('AttachmentPreview architecture check passed.');
  }
}
