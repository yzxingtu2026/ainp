# Eino 适配层边界

`platform/framework/einoadapter`（含子包）是 `github.com/cloudwego/eino` 和 `github.com/cloudwego/eino-ext` 的唯一直接导入位置。业务模块和其他 framework 包只依赖本仓库接口与类型；`platform/tests/eino_import_architecture_test.go` 扫描所有 Go import 并执行该约束。

本阶段锁定 Eino `v0.9.23`，只定义 ChatModel（三种现有协议）、Agent、Runner、Session Store、CheckPoint Store 及 AgentEvent 到现有 RunEvent 的接口骨架，不装配到运行路径。ChatModel 仍需经现有模型解析、凭证和能力校验。事件适配必须保持 `run.delta`、`step.*` 和 `run.*` 的既有契约，并在持久化前应用现有脱敏、安全与租户规则。

Eino v0.9.23 的 ADK 提供 `CheckPointStore`，但没有公开的持久化 Session Store 接口，因此会话存储采用本仓库契约，按 tenant、principal 和 conversation 隔离并以 revision 进行并发控制。新 ChatModel 工厂位于 `framework/einoadapter/model`：调用方先以租户 Alias 经 `Factory.Resolve` 解析并校验能力，再创建三协议模型。OpenAI 使用独立 Responses API 薄适配器，Anthropic 和 OpenAI-Compatible 使用 eino-ext 组件。旧 `aimodelruntime` 适配器仍供旧循环使用，业务入口的切换由后续工单负责。

新 ChatModel 的结构化输出按已解析 Deployment 的有序 `structured_output_strategies` 与协议适配器支持集取第一个交集；空交集拒绝请求。OpenAI Responses 支持 `openai_json_schema` 与 `response_only_function`；Anthropic 支持 `anthropic_output_config` 与 `response_only_function`；OpenAI-Compatible 支持 `openai_json_schema`、`response_only_function`、`json_mode`、`text_json`。`strict` 不选 `text_json`。内部 response function 只映射为结构化文本，不向工具执行层暴露；Generate 和 Stream 都在完成前按请求 Schema 校验响应。

## Action Tool 与确认（Issue #9）

`tooling.NewEinoActionTool` 只能从已投影的 ToolScope 构造 Action 工具。适配器将稳定 InputSchema 投影为 Eino ToolInfo；每次调用由 `ToolService.Load` 刷新 Handle，再经 `ToolService.Execute` 执行，因此 Scope、权限、动态引用、参数验证、脱敏和 Invocation 仍由统一 Tool Runtime 处理。不可从 Eino Tool 直接调用 Action Registry。

当 ToolService 返回 `confirmation_required`，Eino 工具使用 `StatefulInterrupt` 保存确认 ID 和到期时间；前端继续消费既有 ToolConfirmation 与等待事件。确认决策仍由 ToolService 的 Approve/Reject 处理，Resume 从受租户、主体、Scope、Tool 限制的 Invocation 安全结果恢复，不重放 Action。等待中重复 Resume 会再次 Interrupt；过期的 pending 确认须与 Invocation 在同一事务收口为 expired/failed，保存配对的 `confirmation_expired` 安全结果后再 Resume，禁止执行 Action 或留下 pending；critical 保留 ToolService 的拒绝语义。新 Eino 主循环将由 #11 接入本包装层。

`PostgresCheckpointStore` 按 tenant、Run、checkpoint ID 隔离；持久化内容使用应用提供的 32 字节密钥做 AES-GCM 加密，并绑定上述三个 ID 与 schema version。构造时必须提供正 TTL（确认场景不超过 10 分钟）；Run 终态调用 Delete，过期行按 `idx_ai_eino_checkpoints_expires_at` 清理。生产表由 `0073_eino_checkpoints.sql` 创建；密钥由运行环境提供，禁止写入仓库或日志。

## 渐进工具发现（Issue #10）

Eino v0.9.23 的官方 `toolsearch` 中间件在构造时接收完整 `DynamicTools`，用进程内名称/描述关键词检索，再从历史工具结果恢复可见列表。它不能复用现有按租户/主体/ToolScope 过滤的 Registry、PostgreSQL FTS 与可选向量融合，也不写入 `ai_tool_scopes` 或 Conversation 工具工作集。因此本仓库继续使用 `meta:tool.search` / `meta:tool.load`，通过 `einoadapter.MetaTool` 投影为 Eino InvokableTool；检索与加载仍分别调用 `ToolService.Search` / `ToolService.Load`，不另建检索目录。

`tooling.NewEinoProgressiveProjection` 读取当前 Scope 的直接工具和已加载 Action，产出 Eino search/load 包装及 Action 包装。初始投影没有未加载的 Action Schema；`tool.load` 写入 ToolScope 和工作集后，Agent 在下一次模型调用前必须重新取投影，把新 Action 注册进该次 Eino 工具集。`tool.load` 只把新加载的 Definition 返回模型，绝不返回签名 Handle；Action 每次执行仍由 `ToolService.Load` 刷新 Handle 后经 `ToolService.Execute` 重验。非 Action 的直接工具由后续 Agent 主循环装配，不应借此投影绕过 RuntimeSlot 治理。
