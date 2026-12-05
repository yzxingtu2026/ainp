# Eino 适配层边界

`platform/framework/einoadapter`（含子包）是 `github.com/cloudwego/eino` 和 `github.com/cloudwego/eino-ext` 的唯一直接导入位置。业务模块和其他 framework 包只依赖本仓库接口与类型；`platform/tests/eino_import_architecture_test.go` 扫描所有 Go import 并执行该约束。

本阶段锁定 Eino `v0.9.23`，只定义 ChatModel（三种现有协议）、Agent、Runner、Session Store、CheckPoint Store 及 AgentEvent 到现有 RunEvent 的接口骨架，不装配到运行路径。ChatModel 仍需经现有模型解析、凭证和能力校验。事件适配必须保持 `run.delta`、`step.*` 和 `run.*` 的既有契约，并在持久化前应用现有脱敏、安全与租户规则。

Eino v0.9.23 的 ADK 提供 `CheckPointStore`，但没有公开的持久化 Session Store 接口，因此会话存储采用本仓库契约，按 tenant、principal 和 conversation 隔离并以 revision 进行并发控制。新 ChatModel 工厂位于 `framework/einoadapter/model`：调用方先以租户 Alias 经 `Factory.Resolve` 解析并校验能力，再创建三协议模型。OpenAI 使用独立 Responses API 薄适配器，Anthropic 和 OpenAI-Compatible 使用 eino-ext 组件。旧 `aimodelruntime` 适配器仍供旧循环使用，业务入口的切换由后续工单负责。
