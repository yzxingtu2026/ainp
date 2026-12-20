# AI Agent Run Runtime

Agent Run 构造模型请求时必须携带触发消息身份，由 SessionService 投影先选择有界原生图片工作集，并从 canonical Message 投影每轮 Attachment Reference Manifest。未选历史图片与历史文档不得无条件读取；Manifest 从 canonical 会话事实重新注入并计入 Context 预算。前置媒体校验失败保留 `invalid_request` 等 Model Runtime 分类，不得统一退化为 `model_failed`。

Agent Runtime 把不可变 Agent Version 执行为可暂停、可恢复、可审计的 Run/Step。HTTP 只创建或变更 Run 事实；实际循环由版本化 Outbox 触发 Job，禁止在请求中维持无界模型循环。

## 状态与事实

Run 固定 tenant、actor、session/auth version、origin request ID、trace ID、conversation、trigger message、agent version、conversation revision、可选 Page Context 安全快照、当前 ContextSnapshot，以及首次执行生成的 evaluated_at/timezone Time Snapshot。Step 追加记录 context assemble/compact、model、tool search/load/execute、confirmation、finalize，输入输出只保存安全摘要。

Run 状态为 queued/running/waiting_confirmation/paused/completed/failed/cancelled；Step 为 pending/running/waiting/completed/failed/skipped/cancelled。非法迁移 fail-closed，completed/cancelled 不可恢复；failed 只能显式 retry。

## 安全终态协议

每个终态统一写入版本化事实：`terminal_protocol_version`、`terminal_reason`、`completion_reason`、`finalization_mode=model|template|notice_only|none`、`finalization_attempted`、`retryable`、`user_message_key`、`safe_args`、`safe_summary`、`terminal_message_id`，以及 completed/failed/unfinished 工具操作计数。`safe_args` 只包含重试布尔值和这三个有界计数。Run、终态 Event 与 `ai.agent_run.terminal.v1` Outbox 使用同一份安全投影并在同一事务提交，SSE 重连和详情查询不得重新推断终态。

集中决策矩阵只允许以下双轨行为：

- 业务校验、资源不存在、Tool 失败、部分结果及可安全降级的文档/上下文错误，在授权已重验、当前 Provider 未失败、模型上下文可容纳时，可使用 `FailureEnvelope v1` 做最多一次无工具模型收尾。
- Provider/模型认证、限流、超时、不可用、协议错误，授权/租户/安全边界变化，持久化不可用、未知错误和用户取消禁止再次调用模型，直接使用本地化模板或 notice-only。
- Provider 拒绝包含可安全展示文本时，按原文提交 assistant Message，Run 为 `completed` 且 `completion_reason=safety_refusal`；只有拒绝分类时使用本地模板。禁止调用其他模型改写或弱化拒绝。

`FailureEnvelope v1` 由代码从白名单字段构造，只包含稳定终态类别、安全摘要、`retryable`、受控 locale、下一步动作和有界 completed/failed/unfinished 操作计数。禁止接收任意错误 map，也禁止包含 SQL、堆栈、Secret、Token、Handle、对象存储标识、权限内部细节、附件/消息正文、压缩摘要、完整 Tool 参数/Result、Provider 原始响应或隐藏推理。Envelope 仅作为本次临时 user 级输入，不写 canonical Message、日志、Event、Outbox 或普通 API。

模型收尾在调用前原子写入 `finalization_attempted=true`，请求清空 Tool Scope/Tools 并强制 `tool_choice=none`，最多输出 512 Token 且受 Deployment 单次输出上限约束。返回 Tool Call、拒绝、空文本、Provider 错误或超时后只降级一次模板；不得执行 Tool Call、伪造 Tool Result、递归收尾、切换 Provider 或扩大预算。Worker 在调用前后或消息提交阶段崩溃时，恢复只消费稳定 attempt/stream/message 事实：已提交消息补齐终态，未形成可恢复消息则模板降级，绝不重复模型调用。

状态语义保持真实：普通回答和带文本安全拒绝可为 `completed`；Provider、系统、协议和不可恢复 Runtime 故障即使有友好消息仍为 `failed`；用户取消始终为 `cancelled`。模板不是模型内容，不写 assistant Message；`terminal_message_id` 只指向真实持久化 assistant Message。已完成操作计数只统计 `tool_execute + completed + tool_invocation_id`，不得按错误类别或模型文本推断副作用。

## Eino 主循环与上下文

Run 的执行入口保持 Start → Outbox → `ai.agent_run.execute` Job。Execute 在授权重验和 Scope 装配后由 Eino ADK `TurnLoop` 顺序驱动每轮 `ChatModelAgent` / `Runner`。每轮从持久化 ToolScope 重取投影；`tool.search` 搜中即激活后，新工具 Schema 在下一轮可见。模型返回的 assistant Tool Call 必须先追加到 canonical Message，再交给 Tool Runtime 执行；确认暂停、deferred 配对、lease 与恢复仍以平台持久化事实为准。

不再使用 Run 累计 Step、Model Call、Tool Call、压缩次数、Token 或时长预算，也不再进入 `completion_only`。`ai.agent_runtime_budget` 租户设置已废弃，新 Run 的历史 `budget_json` 列写空对象以兼容数据库结构；客户端不得提交预算。`current_step`、调用次数和 Usage 继续作为观测事实，而非停止条件。用户取消与单次 Provider 连接超时仍生效；Job 的 24 小时超时是基础设施故障保护。

单次模型输入仍受 Deployment `context_window - max_output_tokens - floor(context_window/10)` 限制，缺失或非法 Limits 使用 `model.context_budget_invalid`。Eino 管线按可用输入窗口的 85% 触发 Summarization：TokenCounter 先使用真实模型 Usage，再估算新增消息；摘要重试两次、同模型降级重试一次，仍失败则使用原始可容纳上下文。Summarization 完成 Callback 写审计 Snapshot，失败不得伪装成成功。Reduction 缩减大体积工具结果；扩展中间件由 `framework/einoadapter` 注册，业务模块不直接导入 Eino。

Builder 预览约束：

- Conversation `purpose=builder_preview` 时允许 agent 为 `draft` 或 `enabled` 执行；`disabled` 仍 fail-closed。
- `purpose=workspace` 不得执行 `kind=preview` 的 Agent Version。
- 非 builder_preview 路径不得放宽 agent.enabled 要求。
- Builder 消息附件必须复用统一 `AttachmentPicker` / 上传队列；当前仅允许最多 4 张图片，以 attachment ID + revision + 受控 detail 构造 `input_image`，并按当前 Alias 的 vision 能力 fail-closed。禁止另建上传协议或提交 URL、Object Key、base64、tenant_id、短时 Token。

## 执行与恢复

通用 `wait` 后台任务沿 Run `paused`、Step `waiting`、Tool Invocation `running` 保存等待事实并释放 lease；独立 Worker 结算任务后写配对结果及恢复 Outbox，Run 重启时先按 Invocation ID 读取终态结果再续跑。确认后的 `wait` 同样使用该流程；任务未终态时确认恢复不得按缺少 Tool Result 失败。`detached` 在当前 Run 返回任务引用，其终态可在 Run 已完成后向来源会话追加幂等消息。取消 Run 同事务取消未完成的 `wait` 任务；用户单独取消任务由协作式取消与租约心跳传递到 executor。页面捕获继续使用其客户端履行协议，与后台任务共用 `paused`/恢复状态语义。

`detached` 终态由独立 Worker 投递结果消息和站内通知后，以 `background-task-followup:<taskID>` 为幂等键尝试创建同会话 follow-up Run。Run 的触发消息是包含任务类型、终态和中文摘要的 runtime 事件。生成媒体可附带结果引用，沙箱命令按原调用 ID 携带有界工具结果，输出以 user 权限级别进入上下文。新 Run 仍走现有 Outbox→Worker、模型预算和工具确认链。创建时锁定会话并检查当前授权、会话状态、Agent 状态与活跃 Run；已有用户 Run 时让位，来源 Run 尚未结束时重试终态投递。创建失败只记录日志，不回滚已投递的消息和通知；事件重放继续尝试创建，直到成功或触发条件不再满足。

- Worker 使用行锁和短 lease 抢占。同一 Run 的重复 Job、有主 lease 或终态均幂等 no-op；过期 lease 才允许接管。
- 同会话新消息创建 Run 时，先完成页面上下文等可失败校验，再锁定 Conversation，在同一事务中按持久化 revision 取消该用户仍处于 queued/running/waiting_confirmation/paused 的旧 Run，并创建新 Run。事务同时写旧 Run、活动 Step、待处理页面捕获、终态 Event/Outbox，以及新 Run 的 queued Event/Outbox；任一步失败均回滚，失败请求不能取消旧 Run。事务提交后立即停止本进程中的旧执行上下文，跨进程 Worker 由 lease 心跳停止。已提交的旧 Run 最终消息不因抢占回滚。
- 过期 lease 接管时先恢复已提交的最终 assistant Message 或终态收尾；若仍有未完成 Step，标记 `execution_interrupted` 并写失败终态，避免重放可能产生副作用的模型或工具轮次。确认和页面捕获等待仍通过持久化状态与超时 Job 唤醒；页面捕获提交按 Run→capture 锁序与取消串行化。
- 第一次执行经统一 RuntimeContextProvider 生成不可变时间快照；同一 Run 的模型调用、恢复和 retry 复用原快照。动态可信身份/时间区块靠近本轮 user message，固定 Agent instructions 不变。
- Run Start 对可选 Page Context 同步执行服务端 Resolver；只保存安全投影并在触发 user message 附近临时注入。恢复/重试复用原投影，禁止重读当前页面或写入 canonical Message。
- 每次 Job 从 AuthorizationProvider 重新加载 actor 当前权限和 auth version，不使用平台管理员身份或长期 service token。
- 授权恢复后必须沿用 Run 固定的 origin request/trace，并设置 `client=agent`、可信 `agent_run_id`；Job/Outbox 的关联 ID 与 client 只用于投递，不得覆盖最终 Action 执行主体。
- 模型调用只经统一 Model Runtime 的 Eino ChatModel；Runner 消费真实 Stream delta 并立即追加 `run.delta`。每次连接超时为 300 秒；调用前由 Session Store 按序恢复 canonical 历史，再由 Eino 中间件按窗口处理。
- Agent consumer 同时消费结构化事件与独立 terminal result，并直接使用 stream 携带的 Invocation ID。Invocation 已经确定的 `timeout`、`cancelled`、Provider 分类或 `stream_protocol_error` 必须原样写入 model Step、Run 和终态 Event；不得在 channel close 后重新猜测分类。`cancelled` 将 Run/活动 Step 收口为 cancelled，其余模型错误收口为 failed。
- 已发送的文本 delta 保持追加式，不因 Run 失败删除；Tool Arguments 只有在完整 tool call terminal 到达且整个模型 stream 成功时才可进入执行循环。超时或取消发生在 arguments 中途时，禁止解析、补全、执行或伪造 Tool Result。
- ToolScope 只允许 Agent bindings 与 meta search/load。Handle 只在服务端内存使用，不写 Message/Event。
- ToolInvocation 创建后，Tool Runtime 将可信 invocation ID 注入执行上下文；Action Audit 与 ToolInvocation 必须共享 Run 固定的 request/trace，并分别记录 `agent_run_id`、`tool_invocation_id`。
- Knowledge binding 只限定候选 Knowledge Base；每次模型调用前由统一 `KnowledgeRetriever` 使用 Run 当前 actor 重鉴权并执行预算受控检索。结果只能作为 `user` 级不可信参考消息注入，禁止写入 Contract、system/developer instructions、Snapshot 或事件摘要。
- 记忆启用且用户允许自动记忆时，模型调用前由统一 Memory Retriever 执行受预算混合召回；无高质量结果不注入，结果只能进入 `UNTRUSTED USER MEMORY` user reference，Snapshot 只记录 provenance refs。
- 敏感工具复用 ToolConfirmation。批量 Tool Call 遇确认时先为后续调用写完 `deferred_for_confirmation` 配对结果，再固定最终会话 revision、切换等待状态并发布事件。Run 保存 confirmation/invocation 引用并释放 lease；批准执行前和恢复时都校验 actor、auth version、会话 active/revision、Agent/Tool/Schema 和已持久化调用结果。确认成功后按 canonical 顺序恢复 deferred 队列，不限制额外模型或工具调用次数。
- 确认恢复必须同时接受 invocation 的 `completed` 与 `failed` 终态，并为原 assistant tool_call 追加一一配对的成功或失败 Tool Result。`invalid_arguments` 等可纠正失败允许模型生成新参数并发起新的 Tool Call 与逐次确认，禁止修改或复用旧 confirmation；只有确认执行成功才补足收尾 Step 额度。
- 模型返回 tool_call 后，必须先幂等追加 assistant（含 `tool_call`）消息，再追加 tool result；二者成对出现，禁止只落 tool_result。最终无工具回复经 finalize 提交；失败或取消不伪造 assistant 完成消息。

## 事件与敏感信息

Run 事件使用单调 sequence，查询和 SSE 均按 tenant/user + run 过滤，支持 `after_sequence` 续传。事件仅包含状态、游标、Step 类型、安全错误分类和可展示文本 delta；不包含 Secret、工具 Handle、完整敏感参数、压缩摘要或供应商原始响应。

Eino 模型文本 delta 先按 Run 的内存订阅表直推 SSE，再由后台每 100ms 批量写入 `ai_agent_run_events`；模型轮次结束必须刷完待写事件，状态事件须排在此前的 delta 后面。订阅先注册实时通道，再按 `after_sequence` 从数据库与尚未落库的内存批次回放，游标去重后继续接收实时事件；慢订阅者断开后凭游标重连。已终止的历史 Run 若缺少终态事件，订阅用 canonical Message 引用补发一次终态包。内存 fan-out 作用于同一服务进程，部署时 Agent Worker 与 SSE 入口须在同一进程；跨进程部署需要另接共享事件总线。最终 assistant Message 直接经 ConversationService 幂等写入 `ai_messages`，旧 Stream 表仅供历史运行恢复读取，新 Run 不写入。

前端先展示 `terminal_message_id` 指向的持久化 assistant Message；无 Message 时按 `user_message_key` 展示本地化 terminal notice，最后才使用内置通用服务错误。重试按钮必须与 `retryable` 一致，普通用户界面不得展示 `model_failed` 等机器分类。只有持久化事实中存在 `type=tool_execute`、`status=completed` 且关联真实 `tool_invocation_id` 的 Step，才可提示“已完成工具操作不会回滚”；不能仅依据 Run 错误分类推断发生过副作用。

Run/Step 终态与 `ai.agent_run.terminal.v1` 在同一事务提交。requested/resume 事件经 Outbox → Job，Job 使用稳定 idempotency key，崩溃后从 canonical Message、Snapshot、ToolInvocation 和 Confirmation 重建。

`ai.agent_run.execute` 固定路由到稳定 `ai` 资源队列。Demo/生产可部署只消费 `ai` 的独立 Worker，与不消费 `ai` 的通用 Worker 隔离执行槽；本地未配置进程覆盖时仍由单 Worker 消费全部队列。首次持久化 Stream Delta 时记录 `agent_first_delta_latency_ms=first_delta_at-run.started_at`，仅作为结构化时延字段，不把 tenant/user/run ID 作为指标 label。

## 工作流智能体运行

工作流 Worker 在 `workflow.execute` 内经同一个 Eino TurnLoop 和 ChatModelAgent 执行两种 [智能体节点](workflow.md#智能体节点)。工作流负责租约、代次和取消。引用模式读取不可变 Agent Version，自定义模式以不可变工作流版本或草稿调试快照为配置来源，均通过 NodeRun 追溯。自定义执行不创建 Agent、Agent Version、Conversation 或 Message。工作流终态不入会话记忆提取队列。

模型别名在 Worker 侧重新解析，Eino 工厂在创建客户端前再次核对本次解析的部署与能力。按真实窗口、单次输出预留和安全余量计算可用输入。指令和任务本身无法容纳时直接失败。后续轮次先让 Eino 缩减与摘要，再核对实际请求投影。摘要只在本节点的内存中以用户数据保留，下一轮沿用原任务和最新摘要，事件只记录计数。累计模型调用、工具调用、压缩、Token、费用和耗时用于计量，不设置收尾轮次。一次连接超时 300 秒，取消向下传播。工作流 Job 仍有一小时基础设施时限，不提供跨 Job 接续模型循环。

工作流的[结构化回答](workflow.md#从示例声明结构化输出)在每轮沿用同一份格式指令与 `StructuredOutput`。Eino 适配器按部署声明顺序和协议支持选择原生格式。启用可执行工具时排除仅用于回答的函数策略，未启用工具时由适配器收齐该函数的参数并转换为文本，不进入工具执行。没有兼容原生格式时使用格式指令，摘要调用不带最终输出格式。工具轮照常继续，最终文本由 `AgentConfig.ParseOutput` 在成功事务前逐项检查。结构冲突按 `response_mismatch` 结束 AgentRun，节点报告字段路径和修正提示，不保存原始失败回答，不执行自动修复或重试。

迁移 0102 在 0098 基础上允许工作流来源且有实际别名的自定义 Run 省略版本外键，保留会话来源约束、租户内 NodeRun 唯一性和复合关联。全新安装也应用节点外键和唯一索引。开始审计及事件带工作流关联，成功终态与节点结果使用同一事务。重复投递复用已提交结果，失去租约且结果未知的运行按中断处理，不重放可能已发生的调用。

升级前备份数据库。回退时停止 API、Worker 和调度写入。尚无自定义运行时，可在维护窗口核对并执行 `platform/migrations/down/0102_workflow_custom_agent.sql` 恢复非空约束。已有自定义运行时脚本拒绝回退，需恢复升级前备份并核对期间新增数据。迁移账本只支持前进，不手改账本。恢复旧版本生产环境应配套恢复一致的数据库及账本备份。

工作流执行历史的读模型按当前租户、触发主体和父子运行关联投影。模型与工具的原始参数、模型推理和工具结果均不进入执行明细。工作流每轮派发模型前复核模型目标与运行身份；执行工具前复核运行代次、取消和素材授权。历史查询只读，刷新详情不会启动模型或媒体任务。字段与用量口径见[智能体节点的执行记录](workflow.md#智能体节点的执行记录)。

### 确认等待、工具循环与错误诊断

批准确认、恢复确认和恢复后台等待共用会话修订校验。进入等待时，事务在同一会话锁内将修订号和最大消息序号写入等待事件。等待后每一次修订都须对应本 run、本会话已完成的图片或视频任务及其投递幂等键。其他 run 的消息、会话编辑和归档都会阻止恢复。升级前已进入等待的 run 继续支持修订号一致时恢复；缺少等待边界的旧事件在修订号变化时按原规则拒绝恢复。后台媒体通知恰好落在工具调用与结果之间时，模型视图把通知排在该批工具结果之后，历史记录保留原序。

同一工具以相同 JSON 参数连续调用达到阈值（系统设置 `ai.tool_repetition_threshold`，默认 5，范围 2–20）时，不再硬停止运行：含触发调用的批次照常执行，下一轮循环注入系统提醒并收回工具，引导模型基于已有结果向用户自然收尾回复。对象字段顺序和调用 ID 不影响匹配；不同工具或参数会重新计数；用户插话（会话修订变化）重置计数与收尾标记。历史版本曾以 `failed / repetitive_tool_call` 硬停止，该终态文案仅用于回放旧运行。

### 运行时守卫统一自然收尾（框架规则）

重复调用和空输出守卫**不得硬拦截结束对话**：统一在下一轮循环注入版本化系统提示词（`platform/prompts/ai/repetition-wrap-up.md`，经 `prompt.MustGet` 读取）并收回工具（`EnableTools=false`），让模型基于已有结果自然收尾、走正常 `commitFinalAnswer` 完成。提醒重试有界：空输出仅引导一轮，再次空输出才视为真实供应商失败（`model_empty_output`）。会话 Run 与工作流智能体节点共用该规则；用户插话重置守卫状态。

会话与工作流只在完整回复由 Qwen `<tool_call><function=…>` 或 Anthropic `<function_calls><invoke name=…>` 调用块组成时识别文本工具调用。正文中的示例和代码围栏照常返回。首次至第三次命中后，下一轮在原有权限与工具投影下提醒模型使用原生调用。第四次命中后撤回可执行工具，要求模型向用户说明当前操作无法完成。随后仍返回协议文本时，Step 和 Run 以 `model_text_tool_call` 失败。工作流的结构化回答仍按节点声明校验。

命中轮只在模型 Step 的 `output_summary` 记载 `text_tool_call: true`，会话恢复时从这些 Step 还原累计次数。提示词只进入当轮请求。此检测发生在整轮流结束后，会话的 `run.delta` 仍可能传输并记录原文。历史终稿保持原样。此变更无需数据库迁移，回退时部署上一版本应用与 Worker 即可，旧版本可忽略新增的 Step 摘要字段。

工具级失败回执（调用预算 `*_budget_exhausted`、激活失败、参数校验失败）是回传模型的软反馈，不是终态；上下文预算超限触发压缩（`compaction_required`）而非停跑。

仅以下情形保留真实终态：供应商/模型错误、超时、用户取消、内容过滤与安全拒答、确认/页面捕捉/后台任务等待、提醒后仍空输出、撤回工具后仍输出工具协议文本、压缩后仍超上下文窗口。新增守卫一律遵循"下一轮提示词注入 + 自然收尾"，禁止新增硬停跑的行为守卫。

带类型的模型错误沿用供应商分类，未分类 turn 错误记录为 `turn_internal_error`。运行日志按 `run_id` 和 `step_id` 提供分类依据及私有诊断写入状态。生产二进制部署的原始错误排查见 [后端日志规范](logging.md#agent-turn-私有诊断)。
