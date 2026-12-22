# 内置静态网页阅读

Issue #345 提供纯 Go 阅读核心。无需外部阅读服务、浏览器进程或新增部署环境变量，不执行 JavaScript，不携带登录态。JS 渲染增强属于后续工单；静态 HTML 中没有的正文无法读取。

## 下游契约

公开入口为 `framework/webreader.Service.Read(ctx, webreader.Request)`；默认实现 `webreader.New()`。请求只接受 `url` 与 `mode`，不接受 headers、Cookie、Authorization、Credential 或租户身份。下游经公开 Host 装配 API 与 Worker，会同时获得工具和工作流节点，不应导入 AI 实现包或复制抓取器。需要非智能体读取时可直接组合 framework Service。

```go
page, err := webreader.New().Read(ctx, webreader.Request{
    URL: "https://example.com/docs", Mode: webreader.Full,
})
```

`article` 为默认模式：Readeck Readability 抽取主文、标题、作者及摘要。上游 go-shiori 仓库已弃用并推荐 Readeck；采用 MIT `codeberg.org/readeck/go-readability/v2 v2.1.3`。Markdown 使用 MIT `html-to-markdown/v2 v2.4.0`，显式启用 table 插件；该版本兼容平台 Go 1.25.6，不升级全仓工具链。`full` 转换整页；article 提取失败、内容较短、含表格、多个代码块或至少八个列表项时，单次抓取内自动回退 full，返回 `mode=full,fallback=true`。全文仍有预算限制，不能视为无损归档。复杂跨行表格受 Markdown 表格表达能力限制。

结果包含 `url,title,byline,excerpt,markdown,mode,fallback,truncated,untrusted,warning`。所有网页字段（包括元信息）均为不可信参考资料；Markdown 自带不可信前缀，工具描述重复声明边界。禁止把页面内容放入 system/developer 指令、用于授权、自动执行页面提示或将页面声明当作权限事实。输出链接基于最终抓取地址解析，去掉 query/fragment，移除非 HTTP(S) 和带 userinfo 的链接；不采信网页 `<base>`。不抓取图片、CSS、iframe 或其他子资源。完整 URL 不写日志；只记录耗时、截断标记及稳定失败分类。

## 工具与助手

`builtin:web.read` / 模型名 `web.read` 是 owner `experience/webreading` 的 RuntimeSlot，经 `tooling.RegisterBuiltins` 聚合。遵循知识工具模式：可选绑定、conditional loading、direct discovery；运营助手 Contract 将其列为必选 selector，其他 Agent 需显式绑定并发布新版本。只对当前租户、主体、realm、auth version 一致且关联 Agent Run 的 Scope 投影；复用 Handle、Scope、执行重鉴权、调用事实及工具结果脱敏预算。每 Run 最多四次，低风险只读，不新增付费任务或确认回路。既有 Conversation 固定 Agent Version，不因升级漂移；新建会话取得包含新工具的 reconciled 版本，租户自定义 Agent 保留原选择。

返回的 Markdown 上限为 12,000 UTF-8 字节，元信息分别有界；Tool Runtime 仍可按租户预算进一步裁剪，`truncated` 是阅读核心自身的截断标志，Runtime 截断另看通用 `truncation`。正文只进入受治理的工具结果，Outbox/审计/Step 摘要不包含正文或完整抓取参数。请求禁止凭据参数，但调用方仍不得向工具提交任何秘密；平台会话事实会保留用户和模型实际提交的工具调用。

## 工作流节点

节点 `ai.web_read`，配置示例：

```json
{"id":"read","type":"ai.web_read","config":{"arguments":{"mode":"full"},"mapping":{"url":"$input/url"}},"position":{"x":400,"y":0}}
```

也可在 `arguments.url` 填固定公开地址。结果字段映射为 `$nodes/read/markdown` 等（按编辑器实际路径契约引用）。节点绑定 authenticated、tenant 的 `ai.web_read` Action，经统一 Action Invoke 和工作流触发者授权路径执行；不会创建可重复搜索的第二份 Action Tool，也没有额外 HTTP 端点。静态与动态 URL 在执行边界都重验；重试属于无副作用 GET，不会触发付费请求。输出的 `untrusted` 与警告必须传给后续模型节点；不得把结果当作可信工作流配置。

## 安全与资源预算

- URL 只接受公网 HTTPS、默认 443，复用 `aimodel.SafeEndpoint` 拒绝内网/回环/元数据地址，拒绝 userinfo 和带敏感名称的 query 参数。
- 默认 Transport 禁用环境代理、Cookie jar 与连接复用；实际连接重新解析 DNS，整组地址必须为允许的公网地址，然后拨号到已检查的数字 IP，TLS 校验仍针对原始主机。拒绝私网、保留地址和常见 IPv6 转换地址段。每次重定向重验 URL，重建无凭据请求头，最多五跳。
- 20 秒总请求超时（HTTP Client 和 context），TLS 握手 5 秒、响应头 10 秒、响应头 64 KiB。同步复用的 SafeEndpoint DNS 查找沿用其系统解析器语义；实际拨号解析使用请求 context。
- MIME 白名单仅 `text/html`、`application/xhtml+xml`；与音频下载守卫相同地校验声明长度和有界流读取，HTML 采用更小的 8 MiB 上限（包含自动解压后的响应及字符集解码后字节），DOM 最多 100,000 节点，表格 rowspan/colspan 总展开单元格上限 20,000。中文编码由 `x/net/html/charset` 处理。
- `NewWithClient` 仅供受信 Host/测试注入；自定义 Transport 必须自行保证实际拨号的公网限制。生产入口全部使用 `New()`。离线 `Extract` 不执行网络操作，供拥有安全抓取边界的受信导入器使用。

稳定失败分类：`invalid_request,unsafe_url,fetch_failed,redirect_limit,http_status,unsupported_content,response_too_large,empty_content,extraction_failed`；Slot 另有授权和调用预算分类。不返回原始网络错误、上游错误正文、响应头或 Set-Cookie。

## 升级与回退

无数据库迁移、无新增部署环境变量。API 与 Worker 同步升级。回退前停止新工作流运行并等待读页节点结束；删除/替换草稿和已发布工作流中的 `ai.web_read` 节点后再回退，否则旧版本无法执行此节点。已有工具调用/结果与会话消息保持事实，不删历史；使用旧版本重新 reconcile 内置 Agent 后，新会话不再投影该工具。自定义 Agent 若绑定新工具，需先解绑并发布兼容版本。

自动测试、真实网页/模型/数据库/多进程验收及复现步骤见 `platform/tests/web-reading-345.md`。
