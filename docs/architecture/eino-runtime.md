# Eino 智能体运行架构

本文描述当前 `platform/` 的实现边界。模型、工具和会话的业务契约仍由 AINP 持有；Eino ADK 负责单轮模型与工具编排。

## 分层与一次 Run

```text
HTTP Action / AI Workspace
  → conversation.AgentRuntimeService（Run、Step、授权、lease、确认与恢复）
  → conversation.SessionService（Postgres canonical Conversation / Message）
  → einoadapter.RunTurnLoop（ADK TurnLoop）
      → einoadapter.RunAgentTurn（每轮新建 ChatModelAgent / Runner）
          → einoadapter/model.Factory（租户 Alias → 已校验 Deployment → ChatModel）
          → MiddlewareConfig（Reduction → Summarization → MemoryRecall → Extensions）
          → ToolService 投影与执行（每轮重新读取 ToolScope）
  → ai_agent_run_events / SSE subscribe / Workspace
```

`framework/einoadapter` 及其子包是 Eino 和 eino-ext 的唯一直接导入位置，架构测试 `platform/tests/eino_import_architecture_test.go` 守护这一边界。业务模块只能使用平台契约；升级 Eino 0.x 时，先在隔离层处理 API 变化。模型仍由租户 Alias 解析，进行能力、协议、凭证和上下文预算校验；`einoadapter/model.Factory` 构建 OpenAI Responses、Anthropic Messages 和 OpenAI Compatible Chat Completions 对应的模型。

`AgentRuntimeService.Execute` 先验证 Run 和 ToolScope、恢复待确认操作，再用 `RunTurnLoop` 驱动持久化单轮。`runEinoTurn` 每轮重新投影已授权工具，`RunAgentTurn` 创建流式 Runner；`tool.search` 激活的工具从下一轮开始出现在 Schema 中。模型产生的 assistant Tool Call 先写入 canonical Message，工具再通过统一 `ToolService` 执行，保持授权、确认、Invocation 与审计规则。Run/Step、等待确认、租约和终态由平台数据库持有，不由进程内 ADK 状态代管。

## 真流式事件

Eino Runner 的 assistant `MessageStream` 按 chunk 读取，文本增量经 `OnDelta → AgentRuntimeService.emitDelta` 立刻推给同进程订阅者；后台约每 100 ms 批量写入 `ai_agent_run_events`。模型轮次结束会刷完待写 delta，状态事件排在这些 delta 后。事件有单调 `sequence`，终态为 `run.completed`、`run.failed` 或 `run.cancelled`；工具和步骤仍使用既有 `step.*` 等契约。最终 assistant Message 经会话服务幂等写入 `ai_messages`，不能把 delta 当作完成消息。

`POST /api/v1/ai/agent-runs/subscribe` 返回 `text/event-stream`，先注册实时订阅，再按 `after_sequence` 从持久化事件和未落库缓冲回放，按游标去重。客户端断线后带最后已处理序号重连；`POST /api/v1/ai/agent-runs/events` 提供分页回放。独立 Agent Worker 写入的事件由 API 进程每 150ms 尾随数据库回放。`run.reasoning_delta` 与回答增量共用全局有序 sequence。对应代码：`framework/einoadapter/runtime_turn.go`、`modules/ai/conversation/runtime_events.go`、`framework/httpserver/httpserver.go` 和 `frontend/src/service/ai-run-stream.ts`。

## Session、摘要与记忆

`SessionService.Load` 每次从 `ai_conversations` 重建租户、owner、固定 Agent Version、purpose、可见性、状态和 revision，并按 `ai_messages.sequence` 读取已提交消息。写入复用 `ConversationService` 的授权、revision 和幂等事务；`Project` 只生成本轮模型视图。跨进程恢复依赖数据库事实，不依赖 ADK 内存 Session。Eino v0.10.0-alpha.35 的 Session 事件不替代平台消息存储。加密的 `PostgresCheckpointStore` 用于独立中断能力，生产 Run 的确认恢复仍以平台事实为准。

每轮投影先做媒体、附件 Manifest 和输入预算处理；Reduction 限制大工具结果，Summarization 默认在可用输入窗口的 85% 触发。上一轮真实 Usage 与当前投影估算取较大值；摘要失败且原输入仍可容纳时回退，审计写入失败则传播错误。摘要完成 Callback 先触发压缩前记忆提取，再写审计 Snapshot；Snapshot 不是下一轮历史来源。MemoryRecall 中间件在摘要后从最后一条用户消息检索，只把 `UNTRUSTED USER MEMORY` 参考段插入本轮模型视图。长期记忆事实、来源、治理和异步投影仍由 `modules/ai/memory` 管理；不得把召回正文或动态 Prompt 写回 canonical Message。

原生 AutoMemory 在独立上下文选择主题，结果回到数据库重新鉴权和排序。主模型只接受 MemoryRecall 注入。已完成 Run 通过终态 Outbox 触发学习，明确指令和摘要前补提取共用 Evaluation。学习失败不影响摘要审计和主对话。Dream 接收有变更的已授权来源，独立 Job 持有租约，结果仅作个人参考。七个记忆工具仍须绑定，业务工具仍须通过原有确认。详见[事实与投影协议](../development/ai-memory-runtime.md)。

扩展点与完整接线示例见 [中间件扩展指南](../guides/eino-middleware.md)，版本变更见 [Eino 升级指引](../guides/eino-upgrade.md)。
