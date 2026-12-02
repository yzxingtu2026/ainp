# 租户隔离附件系统

- 附件元数据与绑定走 AttachmentService；业务事务只经强类型 `attachment.ResourceLinker` 原子 Bind/Unbind，禁止直写链接表；字节只经 ObjectStore + 短时 transfer token。
- upload prepare 显式协商 `raw|multipart`（缺省 raw）；Token 绑定 transport，旧无 claim Token 仅 raw。raw PUT 与 multipart POST 必须共用数据库原子 claim + `AttachmentService.CompleteUpload`，禁止复制完成链路或进程内锁。
- `Authorization: Bearer` transfer token 不得因共享的 `principal_kind/surface` 被 Web Session Auth 误判；分流后仍由 transfer Handler 完整校验专用 audience、签名、operation、transport、主体、附件、size/variant 与 JTI。不得用前端改传 `X-Attachment-Token` 掩盖服务端分类回归。
- multipart Adapter 只接受唯一 `file` Part，使用流式 `multipart.Reader` 并限制 Body/元数据/Header；禁止 `ParseMultipartForm`、全量内存/临时文件、普通字段、嵌套 multipart、Content-Transfer-Encoding，以及信任 filename/Part MIME。
- 上传失败/取消后 Token 不可重放，附件进入 failed 或按 expires_at 清理；小程序失败必须重新 prepare。日志禁止 Token、Header/表单值、文件名、内容、object key 和底层错误全文。
- `resource_type` 必须注册 AccessPolicy；未注册默认拒绝。
- 下载资源 AccessPolicy 只在 `attachment_download_prepare` 使用真实 AuthContext 执行；签发后的短时 download token 在 TTL 内授权 transfer，禁止复制 Permissions 或在 transfer 重跑资源策略。transfer 仍须校验 token claims、附件当前 `ready` 状态和对应 variant 对象。
- 账号头像使用 `system.account_profile` / `avatar`，只允许当前 AuthContext 主体绑定、读取和解绑自己的 ready 图片；账号表只保存 attachment ID。AI 页面捕获使用 `ai.page_capture` / `capture`，仅当前租户 owner 本人可读写。
- 上传策略经设置 `attachment.upload_policy` + PolicyProvider；业务入口用选择器，附件中心为管理页。
- Picker / 对话只调用 authenticated `system.attachment_mine_list` 查询本人附件；租户附件中心继续使用权限型 `system.attachment_list`，禁止为自助选择器开放管理列表。
- upload/download prepare 返回 transfer token/URL，只供客户端 HTTP 流程，禁止暴露为 AI Tool；模型不得获取凭据后自行访问对象。
- AI 内容查看只经只读 Action `system.attachment_content_inspect`；每次重验 tenant/actor/Client Surface、AccessPolicy、ready、revision 与预算。文档复用 SafeParser，图片复用 AIAssetResolver + 统一 Model Runtime；结果为有界 `untrusted=true` 文本，禁止返回原始字节、Key、URL、token 或 Provider 字段。文档 `status` 必须区分 ready/empty/low_quality/partial_failure；乱码或空提取不得作为 ready observations。
- `system.attachment_get` 的 AI Tool Result 使用独立安全投影，不得暴露 HTTP 管理端可能需要的 Provider/Object Key。
- 派生：`thumb` 为标准变体（约 200²）；状态走独立 CodeSet `system.attachment_thumb_status`；原图 ready 不依赖派生。
- 生成经 Outbox `attachment.ready.v1` → Job `attachment.generate_thumb`；下载 `variant=thumb` 须鉴权；禁止暴露 OSS 处理 URL。
- 缩略图确定性输入错误必须 permanent，基础设施错误 retryable，取消/超时 cancelled；补偿只重放 pending 或 `thumb_retryable=true`，历史/永久 failed 禁止自动重放。
- 后处理扩展（转码/OCR/向量化等非本阶段）：仍走 Outbox→Job→独立 object_key→variant token；多产物再拆 derivatives 表，禁止堆列/另起协议。
- 删除须级联清理 `thumb_object_key`；变更同步 `docs/development/attachments.md` 并 `agent-rules sync`。
- 官方应用与公开 `platform/host` 必须由 system 模块统一注册 raw/multipart Transfer 路由；下游不得复制 Handler。
- 下游受权读取附件只经 `framework/platformresource.AttachmentReader`，必须复核 AuthContext、AccessPolicy、绑定、ready/variant、对象和大小；禁止暴露 object key、token 或内部 Model。
- 下游绑定前校验只经 `AttachmentReader.OpenOwnedUpload`；仅 tenant realm 当前 `Principal kind + id` 本人上传的 ready 原始附件可见，必须要求正数 `MaxBytes` 并在对象打开前后校验大小，返回受限 reader。跨租户、非本人、无认证、非 ready 与对象缺失统一 fail-closed。
- 下游业务级联清理只经 `PlatformResources.AttachmentLinks.UnbindByResourceScopes`：边界为可信 tenant + resource type/id + 可选 fields，link-first 且不依赖附件行；必须注册独立 `CleanupPolicy` 校验 cleanup 权限，禁止复用普通访问策略、uploader 身份或提供按 attachment ID 全量解绑。

详规：`docs/development/attachments.md`
