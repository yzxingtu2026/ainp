# AI 上下文压缩

## Session/Store 与预算

`ai_conversations` 是 Session 元数据的持久来源；`ai_messages` 按 `sequence` 保存不可变 canonical 历史。每次模型 Turn 从 Postgres 重新加载，跨进程恢复不依赖上一次 ADK 内存状态。公开的 `ContextAssembler` 入口是兼容适配，运行时通过 `SessionService.Project` 建立模型视图。

可用输入预算仍由公共模型预算函数计算：`context_window - max_output_tokens - floor(context_window / 10)`。缺失或非法 Deployment Limits 使用 `model.context_budget_invalid` fail-closed。Token 预算与原生媒体预算独立检查；图片工作集只选择当前触发消息与最近历史，未选历史图片不得读取。每轮从完整 canonical 历史重新生成 Attachment Reference Manifest，历史文档只留引用，当前触发文档完整展开且不得静默截断。

## Eino Summarization

Eino ADK Summarization 中间件在可用输入窗口的 85% 触发；TokenCounter 按 Eino 默认计数语义，优先用最近一条 assistant 的供应商 Usage 作基数，再累加后续文本字符数 / 4、每个媒体 part 固定 2000 token，以及工具定义。跨轮重建 ADK Agent 会丢失 ResponseMeta，因此持久化的上一轮 Usage 作为估算下界；图像 Base64 字节不参与计数。`EstimateRequestTokens` 对图片也按每张 2000 token 计入预算。摘要重试两次、同模型降级重试一次。Reduction 处理大体积工具结果。中间件失败时只在原始上下文仍可容纳的情况下继续，审计写入失败不得被当作摘要失败而静默跳过。

成功摘要的 Callback 将摘要及前后消息数量写入 `ai_context_snapshots` 作审计溯源，固定 conversation revision、Agent Version、模型 Deployment、来源 sequence、策略版本和 Token 估算。Snapshot 不作为下一轮模型输入，也不建立新的 parent compaction 快照链；下一轮仍从 Session Store 读取 canonical 消息。Snapshot 不复制原始消息或即时文档解析正文，租户/用户/授权、工具副作用和确认状态始终从结构化运行时事实读取。

可见性契约：`available-chat-models/list` 返回有效 Chat Deployment 的 `context_window`。前端使用 Run 详情的 `context_used_tokens / context_window` 显示上下文用量；该字段取最近完成的 `context_assemble.output_summary.estimated_tokens`，若之后发生成功摘要则取最后一条 `run.compaction_completed.after_estimated_tokens`，直到下一次装配。摘要后估算只计 Eino 投影中的会话内容部分，沿用装配的内容 JSON 字节估算口径，不计 Eino 消息元数据和独立的 system 指令。摘要中间件命中原有阈值后、调用摘要模型前写 `run.compaction_started`；成功写 `run.compaction_completed`（含前后消息数与摘要后估算 token），失败写 `run.compaction_failed`。这些事件与 `run.delta` 共用 Run 的持久化 sequence、订阅和回放；客户端以完成/失败事件收起瞬态提示，并在完成时先显示事件估算值，随后从 Run 详情回读，刷新或重新进入会话也使用同一值。不在事件中写消息或摘要正文。

## 安全与可观测性

Attachment Reference Manifest 不进入摘要或 Snapshot，每次请求都从 canonical 消息重建。文档派生正文只在 Turn 内存中使用；历史文档按需通过附件工具查看。日志、审计和诊断只输出 Snapshot ID、范围、版本、Token、原因与状态，不输出消息、摘要、工具敏感结果或附件内容。
