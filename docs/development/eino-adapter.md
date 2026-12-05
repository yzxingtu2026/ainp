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

Eino v0.9.23 的官方 `toolsearch` 中间件在构造时接收完整 `DynamicTools`，用进程内关键词检索并从消息历史恢复可见列表。它无法复用按租户/主体/ToolScope 过滤的 Registry、PostgreSQL FTS 与可选向量召回，也不持久化 Scope 和 Conversation 工作集。本仓库只向模型暴露 `meta:tool.search`，由 `ToolService.ModelSearch` 统一处理旧循环、Meta Executor 和 Eino 包装；内部 `Search` / `Load` 仍保持原有语义。普通搜索沿用原召回和 degraded 标记，前三个候选自动激活；其余候选及预算或权限变化导致的激活失败会留在结果中，并给出 `select:<name1>,<name2>` 指引。直选最多三个名称，可用模型投影名或 Registry ID，仍经过 Scope、实时权限和预算校验。结果返回新激活 Definition 和状态，不含 Handle。

`tooling.NewEinoProgressiveProjection` 每轮从持久化 Scope 重新读取直接工具和已激活 Action。初始投影没有未激活 Action Schema；搜索激活写入 Scope 和工作集后，下一轮模型调用前重新取投影。Action 执行时仍由内部 `ToolService.Load` 刷新 Handle，再经 `ToolService.Execute` 重验。非 Action 的直接工具由后续 Agent 主循环装配，不借此投影绕过 RuntimeSlot 治理。
