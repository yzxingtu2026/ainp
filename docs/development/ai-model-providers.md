# AI 模型供应商与模型目录

## 边界

业务与 Agent 只能引用稳定 Alias，禁止直接保存供应商模型 ID、Endpoint 或 API Key。解析链固定为：

`Alias -> ModelResolver -> Deployment -> Provider -> ProviderTypeRegistry / CredentialCipher`

模型列表发现、Generate/Stream 与 Embedding Runtime 已纳入平台能力；图片/音频生成、RAG 业务检索与完整 Workspace 仍按各自 Issue 交付。业务只能引用 Alias，不得旁路 Resolver。Provider `protocol` 只描述线协议、认证和请求/响应格式，不代表具体模型能力。

## Provider Type

Provider Type 由代码注册，`protocol` 是稳定契约。注册项包含配置 Schema、是否支持 discovery，以及 Adapter 已实现的能力上限。空 protocol、重复 protocol、非法 Schema、未知 modality/feature 必须在启动注册时失败。

新增协议时：

1. 注册新的 `aimodel.ProviderType`，不得在业务中按模型字符串分支。
2. 如支持发现，实现 `ModelDiscoveryProvider`，输出标准 `RemoteModelPage`。
3. 明确 Adapter 已实现能力。Deployment 勾选不能扩大此上限。
4. 添加 Registry、发现响应限制、错误脱敏和 SSRF 测试。

## Provider 与加密凭证

Provider 按 AuthContext 的 `tenant_id` 隔离。管理员提交的供应商凭证通过 framework-owned Credential Cipher（AES-256-GCM）加密后保存到 `credential_ciphertext`，供应商凭证不支持 `env:*` 引用。平台级 `credential_encryption_key` 必须是 32 字节随机密钥的 Base64，生产通过 `CREDENTIAL_ENCRYPTION_KEY` 注入，不得与 JWT Secret 共用；旧 AI 配置名仅保留一个明确弃用周期。

每次加密使用随机 nonce，并以 `tenant_id + provider_id` 作为 AAD，密文不能跨 Provider 搬用。API 只返回 `credential_configured`；不返回明文或密文。编辑 Provider 时凭证留空表示保留，填写表示重新加密。解密后的凭证只能存在于单次服务端发现/解析请求内存中，禁止进入 API、日志、审计或普通租户设置。

自定义 Endpoint 按业界通用方式填写带版本段的完整地址，例如 `https://api.openai.com/v1`、`https://ark.cn-beijing.volces.com/api/v3`。`framework/aimodel.NormalizeEndpoint` 保留已有版本段（`/v1`、`/api/v3` 等），历史仅填服务根域名（如 `https://api.example.com`）时自动补 `/v1`；Chat、图像、Embedding 与发现 Adapter 共用这一归一化，发现路径为 `{endpoint}/models`。Anthropic SDK 自行追加 `v1/messages`，`AnthropicEndpoint` 因此去掉末尾版本段，填 `https://api.anthropic.com` 或 `https://api.anthropic.com/v1` 均可。Endpoint 仅接受无 userinfo 的 HTTPS 公网地址；localhost、环回、私网、链路本地和不安全重定向均拒绝。发现请求固定超时、分页上限、响应体上限，错误只返回脱敏摘要。

`openrouter_image` 是独立图像协议：Endpoint 留空时使用 `https://openrouter.ai/api/v1`；自定义地址填写完整 API 版本根路径。其发现走 `/images/models`，把结构化 `supported_parameters` 保存为建议 `limits.image_parameters`。其他 Provider 的图像模型也可按 ID 从此全球目录取得建议，再按既有 LiteLLM 快照链降级。OpenRouter `endpoints` 字段只说明其自身路由，不用于推断上游供应商协议。管理员导入后已有的人工字段不随发现刷新而覆盖；启用 OpenRouter 图像 Deployment 必须有可用的图像参数元数据。

## Deployment 与能力

Deployment 是管理员确认后的本地模型资产。远端发现结果只是候选，不得自动创建或启用 Deployment；远端缺少类型/能力时 UI 必须要求管理员确认。手工模型同样必须声明类型、能力和限制。

稳定 model type：`chat`、`embedding`、`rerank`、`image`、`speech`、`transcription`。`vision` 是 chat 输入能力，不是 model type。通用 modality/feature 的有效能力为：

`Provider Adapter 已实现能力 ∩ Deployment 声明能力`

`openai_compatible` 的标准 Chat Completions 适配器能传递 `image_url`，所以 Provider Type 声明 image 输入与 vision 上限。实际模型是否可用于看图仍取决于该 Deployment 是否同时声明 image 输入和 vision；纯文本部署经交集后不能获得看图能力。页面捕获工具通过这项有效能力投影，校验失败时记录模型 Alias、原因、Scope ID 和 Run ID。

兼容协议的模型请求将受信 `developer` 指令转换为 `system`，并放在会话消息之前；工具调用和结果保持相邻，页面捕获图像作为后续 `user` 多模态消息发送。上游 HTTP 错误只保留状态码摘要和分类，不记录响应正文、图片或凭据。

Resolver 再验证调用方 `CapabilityRequirements` 是否为有效能力的子集。非法 modality、feature 或负数 limit 拒绝保存。Embedding Deployment 可通过 `limits.dimensions` / `limits.max_dimensions` 声明默认维度与可覆盖上限；Runtime 在调用前强制校验。

Chat Deployment 的 `context_window` 是供应商声明的单次请求总容量，`max_output_tokens` 是单次响应上限且属于该窗口。Agent Run 不再有累计 Token 预算。Enabled Chat Deployment 必须满足：

```text
context_window > 0
max_output_tokens > 0
max_output_tokens < context_window
context_window - max_output_tokens - floor(context_window / 10) > 0
```

创建、更新、Discovery 批量导入、重新启用、Alias 绑定和 Resolver 必须复用 `framework/aimodel` 的同一预算函数。校验失败使用稳定分类 `model.context_budget_invalid` 和 `limits.context_window` / `limits.max_output_tokens` 字段路径。Disabled 存量非法 Chat 声明可保留用于补充和诊断，但不得启用或绑定；Discovery 未返回可信 Limits 时不得猜测、交换字段或填入超大默认值，管理员补齐前只能保持 disabled。

Enabled Embedding Deployment 在创建、Discovery 导入、更新和重新启用时必须复用统一能力契约：`model_type=embedding`、text input、`embeddings` feature、合法 dimensions/limits，且协议已注册 Embedding Adapter。Disabled 的存量错误声明可保留用于诊断，但不得重新启用；Alias 只能绑定 enabled 且通过该契约的 Deployment。禁止根据远端模型名推断或补造能力。

结构化输出能力独立于传输协议。Deployment 勾选 `structured_output` 时必须同时提供有序 `structured_output_strategies`，取消 feature 时策略必须为空。Runtime 再与所选 Adapter 的策略声明求交集；例如同样使用 OpenAI 线协议的 Deployment 可以分别声明 `openai_json_schema` 或 `response_only_function`。新增供应商复用现有协议时只新增 Provider 和 Deployment 能力；只有线协议、认证或消息格式不同才新增 Adapter。

## Alias 与解析

Alias 是租户内唯一的一对一映射，同一个 Deployment 可被多个 Alias 引用。Alias 在模型目录内联管理，不注册独立菜单。`Resolve(ctx, alias, requirements)` 依次检查租户、Alias、Deployment 状态、Provider 状态、model type、能力、Provider Type 与加密凭证，任一失败都不降级、不跨租户查找。

Resolver 对历史非法 Enabled Chat Deployment 继续 fail-closed，并保留 `model.context_budget_invalid`，使 Agent/Alias 诊断指向管理员配置问题，而不是把它归为用户 Run 预算耗尽。

未来 fallback、权重和容灾应新增目标/策略模型，禁止把逗号列表或路由 JSON 塞进 Alias。

## 示例

```go
resolved, err := app.ModelResolver.Resolve(ctx, "general-chat", aimodel.CapabilityRequirements{
    ModelType: aimodel.ModelTypeChat,
    Features: []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling},
})
```

统一 Generate/Stream 见 `docs/development/ai-model-runtime.md`；统一 Embedding 见 `docs/development/ai-embedding-runtime.md`。

## 发现元数据与来源

Discovery 候选逐模型携带 `suggested_type`、`suggested_capabilities`、`suggested_limits`、`metadata_source`。优先读取供应商返回的字段；百炼 workspace 的 compatible API 列表只给 ID 时，再以同一密钥请求该 workspace 的原生 `/api/v1/models`。原生请求仍执行 `SafeEndpoint` 校验，限制响应体为 2 MiB，失败则继续使用列表及后续回退。

发现结果按 OpenRouter 公共目录实时查询，再按 provider 前缀与模型后缀匹配仓库内 LiteLLM 快照。OpenRouter 请求失败时继续使用快照；两处均无唯一匹配时不伪造类型能力或 token 限制，导入操作打开模型编辑表单供管理员补齐，取消则跳过。匹配采用规范化模型后缀；存在多个候选时优先按供应商族消歧，仍有歧义就视为未收录。LiteLLM 快照附 MIT 来源说明，可用 `platform/framework/aimodel/catalog/refresh.py` 手动刷新。来源标为 `openrouter`、`litellm` 或 `manual`；管理员手动保存后部署来源记录为 `manual`，自动目录导入保留目录来源。Chat 部署仍须通过统一上下文预算校验。

模型目录和供应商页共用发现导入对话框：按游标取完候选页、按模型 ID 去重后展示类型、能力、limits 和来源，并支持按视觉、工具调用、思考、结构化输出和嵌入能力筛选。管理员勾选有目录元数据的候选可直接导入；未收录候选进入模型目录的现有编辑表单，逐个补齐并保存，取消则跳过。人工调整统一放在「高级覆盖」，缺少 Chat 预算时必须补齐后才能导入。

## 工作流生成模型目录

`GenerationModels` 在当前租户内批量读取启用的 Deployment、Provider 与 Alias，复用 Resolver 的能力交集和配置校验。工作流通过 `workflow.node_catalog` 返回 [业务参数矩阵](./workflow.md#工作流生成参数矩阵)，显式别名选择沿用 `ai.alias_list` 权限。目录只供编辑和发布校验使用。执行时重新解析 Alias，调用前用进程内的 `GenerationTarget` 比对实际 Deployment、Provider、协议、端点、远端模型和有效参数。变更时在创建 Invocation 前失败，要求刷新模型。该对象不序列化，也不参与助手工具参数。
