# Eino 模型调用计量

新 Eino ChatModel 工厂通过 `Factory{Recorder: invocationService}` 接入现有 `InvocationService`。模块注册时将 recorder 注入 `Service.NewChatModel`，生产入口自动启用计量。`Factory.Resolve` 仍负责租户 Alias、模型能力和凭证解析；Callback 只接收已解析模型的身份，不读取或保存提示词、输出、凭证与供应商原始错误。

每次 `Generate` 或 `Stream` 开始前，Callback 先写 `ai_model_invocations` 的 `running` 记录。终态沿用 `InvocationService.finish`，保持状态、用量字段、时延和 `ai.model_invocation.finished.v1` Outbox 事件一致。平台 `ChatModel.Stream` 在事件流完成协议与结构化响应校验后才写成功终态；消费者收到校验错误时写 `failed` 和对应错误类别，提前关闭时写取消。直接使用 `EinoModel()` 的调用由原生流结束驱动终态。流式用量取供应商流结束元数据中的最后一份累计值，不累计中间块；未返回 Usage 时保持 token 列为空并标记 `usage_reported=false`。

ADK 直接使用 `ChatModel.EinoModel()` 时也经过同一 Callback 包装。调用方在上下文放入可信的租户 AuthContext；Run ID 优先取 AuthContext 的 `AgentRunID`，其余关联可通过 `einoadapter.WithInvocationMetadata(ctx, alias, metadata)` 传入。模型工厂由 `InvocationService` 注入后才启用持久化，单独构造的模型仍可用于离线协议测试。旧 Agent 循环继续使用原模型运行时，避免双重计量；新循环装配时应只选新工厂的一条计量路径。

验证覆盖 fake Responses API 的 Generate、Stream、错误路径，以及结构化流校验结果与 Invocation 终态一致；数据库用例只迁移调用账本表，在 `AINP_TEST_DATABASE_DSN` 存在时检查租户、request/trace 和 Usage。OpenAI Responses 无专用真实测试供应商，使用 fake 覆盖。真实 LLM 冒烟按 `platform/tests/README.md` 的环境变量契约运行，变量不全时跳过。
