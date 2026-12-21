# 前端统一附件组件

- 业务页通过 `AttachmentField` / `AttachmentPicker` 对接附件协议；上传放在选择器内，禁止拼 object_key 或长期缓存 transfer token。
- Web/Vue 缺省使用 raw PUT；微信小程序显式 prepare `transport=multipart`，按响应的 URL/method/field_name 调用 `wx.uploadFile` / `Taro.uploadFile`，Token 只放 Header，filePath 直接交给平台且失败重新 prepare。
- 小程序禁止将文件全量读为 ArrayBuffer、信任 multipart filename/Part MIME、增加任意表单字段或复用一次性 Token；当前不支持分片/断点续传。
- `AttachmentPicker` 默认 `replace`；绑定型业务必须使用 `append` + `lockedSelectedIds`，锁定已关联项且确认时只返回新增项。
- `AttachmentPicker` 的业务过滤使用 `allowedExt` / `allowedMime` / `maxSizeBytes` / `accept(item)`；上传取全局策略交集，默认不传保持通用行为，过滤不得破坏源分页游标。
- 全局助手/Workspace 共享 Composer 只允许 ready + revision 的 JPG/PNG/GIF/WebP/PDF/XLSX/DOCX/TXT/MD，单项 10 MiB、合计 4 个；图片发 `input_image`，文档发 canonical `input_file`。
- 上传策略经 `attachment.upload_policy` 设置 + `PolicyProvider`；前端预校验拉 `/attachments/policy`。
- `resourceType` 必须用 `ATTACHMENT_RESOURCE_TYPES` 常量；附件中心仅管理页，不是跨业务文件库。
- 个人头像单选替换必须按“绑定新头像 → 更新资料 attachment ID → 解绑旧头像”执行，失败回滚新绑定；认证 store 只保存 ID。
- 宫格仅在 `thumb_status=ready` 时请求 `variant=thumb`；禁止未就绪时 silent 降级拉原图；禁止拼 OSS/ObjectStore URL。
- Picker 与 AI Composer 必须复用 `useAttachmentThumbStatusPolling`：仅在调用方可见且存在 pending 图/视缩略图时短间隔批量轮询当前用户已加载范围并按 ID 合并；全部完成、隐藏或卸载必须停止，不得重置选择、草稿和滚动位置。
- 图片、PDF、视频、text/markdown/docx/xlsx 预览必须复用 `AttachmentPreview` 统一分派器（含知识库文档行「预览」入口），业务页禁止自建 MIME/`img`/`iframe`/`video` 分支或直接预览 Provider URL；组件只接收 attachment ID/标准 Item/业务行描述符 `AttachmentPreviewDescriptor`（已持有授权元数据时跳过附件详情）。
- 预览仅允许 `ready` 的 `image/*`、精确 `application/pdf`、`video/*`、`text/plain`、`text/markdown`、OOXML docx/xlsx；.txt/.md/.docx/.xlsx 扩展名兜底 octet-stream，PDF 不兜底；pptx/老版 office/压缩包等 fail-closed 落下载兜底卡片。文本 >2 MiB 截断展示、非法 UTF-8 转下载兜底；office/pdf >20 MiB 直接下载兜底；其余 Blob 上限 50 MiB。切换、关闭、卸载必须取消请求并回收 Object URL。
- 图片预览交互由 `AttachmentPreview` 统一提供：滚轮缩放限制为 25%–500%，放大后可拖动，双击、切换附件或关闭时复位；业务页禁止重复实现。
- PDF 统一走 `@vue-office/pdf` 受控渲染（禁 iframe）；vue-office 三包精确锁版（docx@1.6.3 / excel@1.7.14 / pdf@2.0.10，MIT）+ vue-demi，`defineAsyncComponent` 按需加载并直引 `lib/v3/*.mjs`，不依赖 postinstall；渲染输入只能是经鉴权 prepare/transfer 的 ArrayBuffer，渲染失败给中文提示 + 下载兜底。
- 变更同步 `docs/development/frontend-attachments.md` 并 `agent-rules sync`。

详规：`docs/development/frontend-attachments.md`
