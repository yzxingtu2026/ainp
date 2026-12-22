# AI 模型统一调用协议

独立 worker 与内嵌 worker 每分钟调用一次 `InvocationService.RecoverStale`，清理开始时间早于 10 分钟的 `running` 调用。10 分钟超过 chat/image 的 300 秒请求上限；重复或多 worker 并发清扫由 `status='running'` 条件保证幂等。失败记录日志，下一周期重试，不改变正常调用的完成和用量路径。

## 调用边界

- 业务只提交 `model_alias`，不得直接指定 Provider、Deployment、远端模型 ID、Endpoint 或凭证。`ModelResolver` 按租户、启用状态及所需能力解析 Deployment。
- Chat 统一由 `framework/einoadapter/model.Factory` 构建 Eino 模型：OpenAI 使用 Responses API，Anthropic 使用 Messages API，OpenAI Compatible 使用 Chat Completions。未知协议直接失败。原 `framework/aimodelruntime` 手写 Chat HTTP Adapter 和协议注册表已移除。
- Embedding 仍走 `EmbeddingRuntime.Embed` 与 `EmbeddingAdapterRegistry`，支持 OpenAI 和 OpenAI Compatible `{endpoint}/embeddings`；详见 `ai-embedding-runtime.md`。
- 自定义 Endpoint 按业界通用方式填写带版本段的完整地址（如 `…/v1`、火山方舟 `…/api/v3`）；历史仅填服务根域名时框架自动补 `/v1`，见 `ai-model-providers.md`。调用前仍须验证 Deployment 的上下文窗口和输出预留；非法 Limits 以 `model.context_budget_invalid` 失败。

## Agent Run 模型选项

`agent-runs/start` 可选传 `model_alias` 和 `reasoning_effort`（`off` / `low` / `medium` / `high`）。未传时不添加模型请求字段，继续使用固定 Agent Version 的 Alias 和既有 Provider 默认行为。显式 Alias 在 Start 阶段按当前租户的启用 Alias、Deployment、Provider 和流式/工具能力校验；推理档位还要求 Deployment 有效能力包含 `reasoning`。选项存入 Run，独立 worker 恢复 Run 后用于上下文预算、ADK 调用和 Invocation 归属。前端从 `available-chat-models/list` 取得租户可用模型和推理能力，按会话保留选择。

协议参数仅由 `framework/einoadapter/model` 投影：OpenAI Responses 使用 `reasoning.effort` 并附带 `reasoning.summary=auto`（否则服务端只内部推理、不回传 `reasoning_summary_text` 增量），OpenAI Compatible 使用 `enable_thinking` 和档位预算 `thinking_budget`，Anthropic 使用 Claude `WithThinkingConfig` 的 `budget_tokens`。无 reasoning 能力时不投影推理参数。Responses 的 `off` 不展示，因为部分部署不接受 `none`。Anthropic 的预算必须小于部署的 `max_output_tokens`；不满足的档位不展示，API 显式请求也会被拒绝。`reasoning_tokens` 沿用模型 Invocation 用量字段，不新增单独计数路径。

## 生成与流式输出

统一输入由消息、内容 Part、工具、结构化输出和超时组成。Eino 将三种协议的真实流式结果投影为平台 `StreamEvent`；事件序号必须单调，Item 先开始再增量，只允许一个终态。客户端断开和请求超时必须传播取消。

平台 `ResultStream` 使用有界 `Events` 与独立的 buffered `Terminal`。`Terminal` 在 Invocation 终态持久化后报告最终错误；consumer 不得仅根据事件 channel 关闭判断结果。已识别的终态优先于同时发生的取消、deadline 或连接关闭；无终态的 EOF 才归为 `stream_protocol_error`。未完成的 Tool Arguments 不得执行。

供应商拒绝应映射为受控的 `content_filtered` 或安全文本。Agent Runtime 只可原样交付安全拒绝文本，或使用本地化模板；禁止把供应商原始响应、请求正文及错误细节写入日志、账本或 Outbox。

Anthropic Messages 的 HTTP 错误须从 SDK 的结构化状态码分类；经 ADK 包装后仍保留 `invalid_request`、鉴权、限流等原类别及安全的 `http_<状态码>`，不得把可识别的 4xx 误记为 `provider_unavailable`。图片 Agent Run 回归须经过 `RunAgentTurn` 多模态投影，真实供应商测试仍按 `platform/tests/README.md` 的显式环境变量启用。

Anthropic 与 OpenAI Compatible 的可信 `developer`/`system` 消息在模型适配边界统一提到对话前，并投影为 `system`；尤其是图片附件引用清单必须保留可信指令身份。Claude 的 Eino 适配器不接受首条 `developer` 消息，也不会将中途的 `developer` 自动视为可信指令。图片回归覆盖上传 API、独立 file/AI worker 与真实 JPEG 请求投影。

Responses API 的 `response.failed` 与非 2xx 响应在适配器边界统一分类：参数/请求类 4xx 为不可重试的 `invalid_request`，鉴权、权限、限流和服务故障沿用各自类别与重试语义。公开摘要只保留经格式校验的错误 code 和已知安全的数值范围诊断；任意供应商 message 仅留在进程内 cause。普通 Generate、Stream 及 Eino callback 的失败终态均从已清洗的 `RuntimeError.Message` 写入模型调用账本；流式读取错误必须保留该错误，不得替换为通用错误。Agent Run 与模型调用账本不能保存完整供应商响应体。

## 结构化输出

业务只声明 `StructuredOutput` 的名称、JSON Schema 和 strict 期望。`framework/einoadapter/model.SelectStructuredOutputStrategy` 按 Deployment 声明顺序与当前协议已实现策略取交集，空交集失败。当前实现包括 OpenAI Responses 的 JSON Schema、Anthropic 的 output config，以及各协议适用的 response-only function；OpenAI Compatible 还可用 JSON Mode 或文本 JSON。

Response-only function 是模型内部的输出约束，不注册 Tool、Scope、Handle 或 Confirmation，也不产生工具执行事实。OpenAI 两种协议在该模式下关闭思考扩展。响应必须按 Schema 校验；截断、拒绝、非文本或无效 JSON 均失败。`StructuredOutput + Stream` 当前失败关闭，由非流式 Generate 完成整份验证。

## 调用账本

模型调用在访问供应商前写入 `running` Invocation。Eino callback 或 Embedding Runtime 完成终态更新，并在同一事务写入 `ai.model_invocation.finished.v1`。遗留 `running` 只恢复为 `unknown`，不重放模型调用。

账本和 Outbox 仅存路由标识、状态、时间、用量、finish reason、受控错误分类、安全摘要和关联 ID。Embedding 可额外记录 purpose、item count、输入字节、dimensions 与子批数。提示词、模型输出、工具参数、向量、凭证、供应商原始错误和响应体均不得持久化。

## 测试

协议测试集中在 `platform/tests`。使用三协议 Eino fixture 验证请求/响应映射、工具配对、结构化输出、真实流式事件、取消与敏感字段；用 PG 集成测试验证 Invocation 终态和租户隔离。真实模型测试仅通过 `AINP_TEST_LLM_*` 显式启用，环境变量缺失时跳过；两组变量与协议的对应关系（`AINP_TEST_LLM_RESPONSES_*` 实为 anthropic）见根 README「测试与验收」节与 `platform/tests/README.md` 的环境契约表。

## 同步音频生成

下游通过 Host 装配的 `App.SpeechRuntime` 和 `App.AudioRuntime` 调用公共方法。请传入已认证的租户上下文，使用[模型目录](ai-model-providers.md#语音合成与音频生成330)中的 Alias。需要在编辑与执行间校验目标时可传入 `ProjectGeneration` 返回的 `Target`，调用前会重新解析并比较。

```go
speech, err := a.SpeechRuntime.GenerateSpeech(ctx, aimodelruntime.SpeechGenerateRequest{
    ModelAlias: "voice-default", Text: "欢迎使用。", Voice: "longanhuan_v3.1", Language: "Chinese",
    Instruction: "请用温柔的语气慢慢说。", // Alias 指向 Qwen-Audio-TTS 或方舟，旧 Qwen3-TTS 忽略
})
if err != nil {
    return err
}
_, _, err = a.CreateGeneratedAudio(ctx, attachmentID, "welcome.wav", speech.MediaType, speech.Data)
if err != nil {
    return err
}
audio, err := a.AudioRuntime.GenerateAudio(ctx, aimodelruntime.AudioGenerateRequest{
    ModelAlias: "sound-default", Prompt: "五秒海浪声", OutputFormat: "mp3", SampleRate: 44100,
    Instruction: "保持平静、轻柔的风格。",
})
if err != nil {
    return err
}
_, _, err = a.CreateGeneratedAudio(ctx, anotherID, "waves.mp3", audio.MediaType, audio.Data)
return err
```

单次超时覆盖同步生成和一次安全下载，调用方的 Context 可以更早取消。两家链接有效期均约 24 小时，方舟另有 100 次下载限制。结果只交付字节和元数据。调用方及时保存附件，重试保存时复用附件 ID，避免重复付费生成。

`speech` / `audio` 调用先写 running，再将终态与 finished 事件同事务落库。百炼仅取供应商报告的字符数，方舟取毫秒数。未报告用量和美元费用保留空值，不推算 Token 或费用。下载失败仍保留已收到的计量和请求 ID。Instruction 使用有效 UTF-8，平台最多 600 个 Unicode 字符；协议映射及文档核对边界见[语音指令](ai-model-providers.md#语音指令342)。禁止将文本、指令、音色、供应商原始错误、签名链接或音频字节写入账本、事件和日志。供应商 401 归类为模型凭证错误。超过 35 分钟仍处于 running 的调用可恢复为 unknown，不自动重放。
