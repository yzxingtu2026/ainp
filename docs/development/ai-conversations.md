# AI Conversation 与上下文装配

Canonical Message 永久保留附件 ID、revision、sequence 与顺序。Run 的 Context projection 不等于 canonical 改写：图片累计超过单次媒体预算时，只选择当前触发消息和最近历史组成有界原生工作集；每次 Run 另从全部 canonical `input_image` / `input_file` 确定性投影 Attachment Reference Manifest，固定包含 `source_sequence + attachment_id + attachment_revision + content_kind`。禁止删除历史附件或把会话生命周期累计附件数当成单次 Provider 上限。

## 边界

Conversation 是租户内、供应商无关的会话事实边界。它固定一个明确的 `agent_version_id`；Agent 发布新版本不会改变已有会话语义。Message 是不可变追加事实，模型运行、压缩和 Workspace 都只能引用或追加，不能覆盖已提交消息。

会话必须声明 `purpose`：`workspace`（默认）或 `builder_preview`。列表缺省只返回 `workspace`，Builder 调试会话不得混入 Workspace；`purpose=workspace` 禁止钉 `kind=preview` 的 Agent Version。

本层不调用模型、不执行工具。Postgres `SessionService` 每轮从 `ai_conversations` 重建 `SessionValues`（租户、owner、固定 Agent Version、purpose、可见性、状态与 revision），按 `ai_messages.sequence` 读取已提交的 canonical Message；跨进程恢复不依赖进程内 ADK 状态。`SessionService.Project` 生成模型视图并计算预算；旧 `ContextAssembler` 入口保留为兼容适配。压缩由 Eino Summarization 中间件执行。

## 权限与可见性

- Conversation、Message 与 Agent Run 是所有 tenant 已登录用户的自助能力，不要求额外角色 permission；管理 Agent、Slot、模型或知识库不属于本层。
- `tenant_id`、owner 和当前 actor 只来自 `AuthContext`。Conversation / Run owner 使用 `AuthContext.PrincipalID`；社区等非 Account 主体不写独立 `user_id` 也能建立 private 会话。
- 已注册 Client Surface 上的已登录主体通过 Host 投影路径使用同一套运行面 Action，例如 `{PathPrefix}ai/conversations/create-for-slot`、`messages/create`、`agent-runs/start|get|subscribe|cancel` 与 `tool-confirmations/list|approve|reject`。管理端运行中使用 POST `agent-runs/subscribe` SSE；`events` 游标接口保留给恢复检查等按需读取。
- `create-for-slot` 只解析当前 Surface/Principal 允许的 Slot；社区主体不得解析 `workspace.default`。
- 默认 `private`，只有 owner 可见；`tenant` 会话可供同租户授权用户读取。
- 跨租户、无权 private 会话、消息和 Snapshot 统一按不存在处理。
- 客户端只能提交 `user` 消息，不能伪造 `assistant`、`system` 或 `tool`。
- 图片只保存 `image_attachment_id + attachment_revision`，文档只保存 `file_attachment_id + attachment_revision`。客户端不得提交 `derived_text`；每次提交和 Run 装配都必须重新经过附件 AccessPolicy、ready、MIME、大小与 revision 校验。

## 并发与幂等

- Conversation 使用 `revision` 乐观锁；重命名、归档和恢复必须提交当前 revision。
- `message_create` 强制 `Idempotency-Key`。唯一键为 `(tenant_id, conversation_id, idempotency_key)`，相同请求不会产生第二条消息。
- 消息 sequence 在会话事务内分配并具有数据库唯一约束；游标分页只使用 sequence，不以不稳定时间戳翻页。
- Conversation revision 在每次消息提交后递增，因此旧 ContextSnapshot 可审计，但不能被当作最新上下文。

## Content Part 与敏感信息

助手生成图片以 assistant `output_image` Content Part 持久化，字段为 `image_attachment_id` 与精确 `attachment_revision`。投影复用 `input_image` 的附件授权、revision 校验、四张原生图工作集和附件引用清单；工作集外只给模型引用说明。前端消息列表复用通用附件缩略图轮询与预览，附件不可用时只显示安全占位，不显示附件 ID。

Message content 复用 `aimodelruntime.ContentPart`。数据库保存最终 canonical Content Parts；流式 delta 属于内部可重放传输事实，不能替代完成快照，也不能创建多个 assistant Message。模型思考保存为 assistant 消息中的 `reasoning_text` part，按原轮次与回答、工具调用一起经过会话写入和读取治理；向模型重建历史时跳过该 part，避免把私有思考作为下一轮提示词。

Anthropic 部署可在 `config.thinking_budget_tokens` 设置不少于 1024 的整数启用 Claude thinking；未设置时沿用供应商默认行为。模型仍须支持该能力并提供足够的输出预算。

Runtime 为 deferred retry Tool Call 持久化 `retry_of_tool_call_id`，该字段只表达审计与恢复 lineage，不进入执行参数、授权或 Provider 私有字段。Canonical 历史完整保留原 Call/deferred Result 与 retry Call/最终 Result；ContextAssembler 和 Compactor 向模型提供业务视图时，仅在原 Result 确为 `deferred_for_confirmation`、原/retry Call 与 Result 唯一且 Tool/参数一致时，移除 retry Call/Result，并以原 Call ID 归一最终 Result。投影不得修改 canonical Message，字节预算可继续按 canonical 保守计算；孤立、重复、歧义或非法 Result 不折叠并 fail-closed，确保所有 Provider 始终获得合法的一一配对 Call/Result。

消息正文、附件内容和 Snapshot payload 不进入普通日志、Outbox 或审计摘要。审计只记录会话管理 mutation 的资源与结果。

当前触发消息中的即时文档正文只在 Run 内存中由 `DocumentResolver + SafeParser` 展开为 `derived_text`。历史文档不得在每轮无条件读取或解析，模型需要内容时通过 `tool.search -> tool.load -> system.attachment_content_inspect` 按需查看。canonical Message 和幂等重放始终保留 `input_file` 引用；刷新/恢复时前端按当前附件授权读取显示元数据，失败只显示安全不可用状态。

## ContextSnapshot

Snapshot 固定 conversation revision、Agent Version、模型 Deployment、来源 sequence 范围、kind、策略版本与 Token 估算。Eino Summarization 的完成 Callback 写入审计 Snapshot；每轮模型输入重新从 Session Store 读取 canonical 历史，旧 parent compaction 快照链不再由 Runtime 产生。Runtime Context 不是 Message；Snapshot 不保存完整动态 Prompt、称呼或记忆正文。Snapshot 创建使用租户内会话级幂等键，创建后不可覆盖 payload。

Eino Summarization 的 Snapshot 只保存摘要审计信息、消息数量与来源 sequence 范围，不保存 retained messages 或解析后的文档正文。Attachment Reference Manifest 不进入 Snapshot；Runtime 每轮都必须从 canonical Message 重新投影并注入 Manifest，不能依赖摘要或历史 Tool Result 偶然保留附件 ID。

## 前端边界

管理端工作台、全局助手和 Builder 预览共用 `frontend/src/service/ai-run-stream.ts` 的 POST + Bearer SSE 解析及 Run watcher。订阅用 `after_sequence` 续传，按 Run ID 与 sequence 去重；执行期间由事件触发状态及 canonical 消息刷新，不定时轮询。连接中断时按游标重连，并以低频 Run/消息快照兜底。终态或等待人工操作时停止订阅，组件卸载及会话切换时取消请求。`run.delta` 与 `run.reasoning_delta` 都只用于临时展示，后者 payload 为 `{"delta": "..."}`；两类事件共用 sequence、100ms 批量落库及跨进程 DB 尾随回放。`step.completed` 和 Run 终态后重新读取 `messages/list`，以已提交消息为准，不能把 delta 当作 canonical Message。

流式显示统一经 `createSmoothTextBuffer` 入队，按动画帧自适应出队；sequence 去重仍由 watcher 完成。触发消息刷新或进入终态时先同步 flush，切换会话或取消时 clear，避免旧帧污染新 Run。工作台与 Builder 预览使用 `createSmoothScrollFollower` 跟随新增内容；距离底部超过 120px 或用户主动上滚时停止跟随。Markdown 渲染器复用 Marked 实例，流式文本按帧合并解析并继续经过 DOMPurify；代码块、表格、列表、引用等边界可能回溯影响前文，因此保持全量解析以确保与最终 canonical 渲染一致。

### 运行中的消息队列

工作台和侧栏复用同一个会话队列。运行处于 queued、running、waiting_confirmation 或 paused 时，用户继续发送会得到已分配 sequence 的 queued 消息。输入框为空时可停止当前回复，有文字或附件时可继续发送。队列通过 `ai.message_list(status=queued)` 恢复，历史通过 `status=committed` 读取。`ai.message_queue_cancel` 只允许作者撤回仍在排队的消息。编辑先恢复附件访问所需的元数据，撤回成功后把文本和附件放回草稿。

排队消息默认等待当前回复结束，不中途进入模型上下文。作者在队列条上显式点击插话（`ai.message_queue_interject`，仅本人 queued 项，幂等）后，消息才获得在工具轮次边界插话的资格；撤回编辑会连同插话标记一起取消。

Worker 在每轮装配模型上下文前只提交队首一条标记插话的队列消息（逐条插话，其余标记消息等下一个轮次边界），并在同一事务更新会话与 Run 的 conversation revision，写入含 message_ids 的 `queue.consumed`。未标记的消息在等待确认或工具执行期间保持原状。入队时分配的 sequence 仅用于队列排序；commit 时按提交顺序重新分配 sequence（当前最大值顺延），保证历史与游标按「用户消息—回复」的真实交错顺序排列，模型投影另按 committed_at 排序兜底。记忆抽取仍锚定 Run 的 TriggerMessageID。

Run 完成、失败或用户停止时，只取剩余队列（无论是否标记插话）的队首一条 commit 并起一个后续 Run，其余留在队列中；后续 Run 终态时再取下一条，链式续跑直到队列清空。首条剩余消息触发续跑，执行沿用 Outbox → Job 与 Worker 重新鉴权路径。客户端通过终态事件或 Run 详情中的 `follow_up_run_id` 切换订阅。显式 Start 接管时，队列整体提交、旧 Run 取消和新 Run 入队共享事务。

## 会话自动标题

工作台可通过租户设置 `ai.conversation_auto_title` 启用首轮自动标题，并选择租户 Chat Alias。新会话先以「新会话」作为稳定兜底；首个 Run 成功提交终稿后，Outbox 将标题任务交给 AI Worker。任务只读取首条用户文本和首轮助手终稿，通过结构化输出生成最多 20 个字符的标题。失败、超时或 Worker 不可用时保留兜底标题。

自动标题只处理非临时 Workspace 会话的首轮 Run。用户更新标题会清除自动标题状态，正在执行的标题任务不会覆盖手动修改。设置默认关闭，标题任务使用统一 Model Runtime，调用计入模型用量；标题写回使用会话 revision，工作台在任务期间短轮询会话列表以同步结果。

标题任务在调用模型前记录有时限的 claim。Worker 在重试时只回收已过期的 claim，避免进程异常后会话长期停留在生成中，也不会让仍在执行的任务被重复调用。

## 运营助手语音与音频（#331）

`system.operations` 在租户控制台按模型配置直接投影两个付费工具，均为 medium 风险、禁止手工绑定，每个工具每轮 Run 最多调用 4 次。沿用 Run 确认策略，ask 逐次确认，auto 和 full 沿用付费自动授权。默认等待，指定 `async=true` 时后台执行。两种任务的截止时间取 `ai.audio_request_timeout_seconds`（30–1800 秒，默认 300 秒）。

| 工具 | 租户设置中的 model_alias | 参数 |
| --- | --- | --- |
| `builtin:speech.synthesize` | `ai.default_speech_model` | 必填 text（1–600 字符）、voice。选填 instruction（平台 ≤600 Unicode 字符，情感/语速/风格/方言；旧 Qwen3-TTS 忽略），按协议选填 language、output_format（wav/mp3，百炼只用 wav） |
| `builtin:audio.generate` | `ai.default_audio_model` | 必填 prompt（1–10000 字符）。可选 instruction（平台 ≤600 Unicode 字符，情感/语速/风格/方言）、voice、sample_rate 和 output_format（wav/mp3/ogg_opus，Opus 仅 48000 Hz） |

instruction 随工具输入、wait/detached 任务载荷和 Worker 公共请求透传，属于用户内容，不进入 Invocation/Outbox/运行日志；协议映射与回退见[语音指令](ai-model-providers.md#语音指令342)。

语音使用[百炼音色名](https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u)或[方舟豆包 TTS 2.0 裸 ID](https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1)。音频生成仅接受方舟 `speaker://ID`，不接受文件、任意 URL 或裸 PCM 输出。音色错误通过适配器的受控说明纠正。

任务由 Worker 重新鉴权，用公共 GenerateSpeech / GenerateAudio 生成，CreateGeneratedAudio 保存。附件 ID 为 URL 命名空间内 `task_type:task_id` 的 UUIDv5。恢复先查当前租户及原主体可读的 ready 音频，已有则复用。上次付费结果未知且未找到附件时提示核对，禁止自动重发。等待完成用 `generated-audio:<task_id>` 追加 assistant 消息。后台模式沿用 `background-task:<task_id>` 去重，成功时通过 Outbox 请求站内通知并沿用续跑机制。时长只取与附件 ID 和 revision 一致的任务结果。模型只接收有界文字说明及引用清单，音频字节、下载地址和凭据均不进入上下文。

### 下游租户 HTTP 调用

后端升级到包含本功能的 Tag 后，给调用账号授予对应 Action 权限。POST 请求使用租户登录凭据、JSON 和客户端生成的 `Idempotency-Key`。两个端点同步返回，必须显式传 `waive_confirmation=true` 授权付费，不接受 async、模型凭据或租户字段。只向助手投影上述内置工具。

| 权限和 Action ID | 路径 | 示例请求体 |
| --- | --- | --- |
| `ai.speech_synthesize` | `/api/v1/ai/speech/synthesize` | `{"text":"欢迎参加演示","voice":"Cherry","waive_confirmation":true}` |
| `ai.audio_generate` | `/api/v1/ai/audio/generate` | `{"prompt":"五秒钟的海浪声","output_format":"mp3","waive_confirmation":true}` |

成功信封 data 包含 `attachment_id`、`revision`、`media_type`、`size_bytes` 和供应商提供的 `duration_ms` 或 `characters`。同一次请求重试复用幂等键。使用本人凭据 POST `/api/v1/system/attachments/download/prepare`，传 `{"id":"<attachment_id>","variant":"original"}`，核对摘要后按附件协议下载。不得记录传输令牌。

### 发布与回退

沿用 #330 的 0115 迁移，无新增环境变量、表或索引。API、Worker 和前端配套发布。回退时先撤回两个 Action 权限、停用新生成入口并等在途任务与通知收尾。可通过清空两个默认模型配置停止新工具投影。已存在 `output_audio` 的会话需要保留本版读取和投影逻辑，旧版无法解析该消息类型，不能直接降级这些会话的服务。保留原消息、附件、计量和 0115，不删除历史数据。
