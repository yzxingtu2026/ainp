# AI 模型供应商与模型目录

## 边界

业务与 Agent 只能引用稳定 Alias，禁止直接保存供应商模型 ID、Endpoint 或 API Key。解析链固定为：

`Alias -> ModelResolver -> Deployment -> Provider -> ProviderTypeRegistry / CredentialCipher`

聊天、向量、图像、视频、语音和音频均按部署固定的单一协议执行。供应商的 `protocols` 描述可选传输协议、认证和请求/响应格式，模型实际能力仍由部署声明并与所选协议取交集。

## Provider Type

Provider Type 由代码注册，`protocol` 是稳定契约。注册项包含配置 Schema、是否支持 discovery，以及 Adapter 已实现的能力上限。空 protocol、重复 protocol、非法 Schema、未知 modality/feature 必须在启动注册时失败。

新增协议时：

1. 注册新的 `aimodel.ProviderType`，不得在业务中按模型字符串分支。
2. 如支持发现，实现 `ModelDiscoveryProvider`，输出标准 `RemoteModelPage`。
3. 明确 Adapter 已实现能力。Deployment 勾选不能扩大此上限。
4. 添加 Registry、发现响应限制、错误脱敏和 SSRF 测试。

## 供应商、部署与发现协议（#329）

- `providers/create` 和 `providers/update` 均提交非空 `protocols` 字符串数组，例如 `["openai","openai_compatible","dashscope_video"]`。服务按注册表逐项校验，去掉首尾空格，按首次出现顺序去重。列表和详情只返回 `protocols`。所有协议共用一个 Endpoint 和一份凭证，留空地址时各适配器沿用自己的默认行为。
- `config` 按选中协议的 `config_schema` 并集校验键名，持久化为平铺的 `config_json`。编辑端保留仍适用的配置，移除协议时去掉其独有键。供应商配置不覆盖部署的模型参数。
- `provider-types/list` 从注册的能力上限投影 `model_types`。新建部署与批量导入每一项都可传 `protocol`。省略时先过滤可用协议，再优先取 `openai_compatible`，否则取唯一匹配项。剩余多项时要求明确选择，避免按数组排列顺序路由。显式指定必须属于该供应商且匹配类型，不匹配时拒绝请求。
- 编辑部署省略 `protocol` 会保留原值。修改类型或协议会重跑校验，重新启用及绑定 Alias 时也校验原协议。修改供应商协议顺序或新增协议不会迁移部署。移除仍被启用或停用部署引用的协议返回 `CodeConflict`，提示按代码列出受影响的部署。
- 管理端编辑供应商与部署时提交读取到的 `revision`，版本冲突请刷新。服务在同一事务内锁定供应商后校验协议和写入部署，批量导入按供应商 ID 排序加锁，整批原子提交。发现和执行不会持有这些锁。
- `providers/discover-models` 的可选 `protocol` 只在已选且支持发现的协议中按同一规则选择。管理端翻页和跳转补录保留发现协议。导入时优先使用与类型相符的发现协议，也可逐项选择其他匹配协议。发现结果仍按供应商和远端模型 ID 判重。
- `providers/delete` 接收 `{"id":"供应商 ID"}`，要求 `ai.provider_delete` 权限，仅可删除已停用、模型目录为空的供应商。操作审计标记 `ai_provider`，风险为破坏性，凭据边界排除 AI 暴露。不会级联清理引用或历史台账。若历史库的外键仍保护调用记录或知识索引，保留旧行并核对引用。

| 模型类型 | 可启用的内置协议 |
| --- | --- |
| chat | openai、anthropic、openai_compatible |
| embedding | openai、openai_compatible |
| image | openai、openai_compatible、openrouter_image |
| video | ark_video、dashscope_video |
| speech | bailian_qwen_audio_tts（推荐）、bailian_tts、ark_audio |
| audio | ark_audio |

百炼语音有两套互不兼容的契约：`bailian_qwen_audio_tts`（推荐）对应 Qwen-Audio-TTS 系列（`qwen-audio-*`，SpeechSynthesizer 端点，默认音色 longanhuan_v3.1）；`bailian_tts` 对应 Qwen-TTS 系列（multimodal-generation 端点，默认音色 Cherry）。暂按远端模型 ID 的 `qwen-audio-` 前缀分流：`bailian_tts` 部署的 Qwen-Audio-TTS 模型也会自动走新契约。

Anthropic 可作为停用向量目录的候选。当前注册表和运行时没有 Anthropic 向量适配器，启用前必须改选支持向量的协议。图像模型的参考图仍遵循所选协议，OpenAI 官方适配器拒绝参考图，兼容适配器支持 generations 的 image 字段。OpenRouter 图像部署启用前须有 `limits.image_parameters`。

## 升级与回退

不新增环境变量。维护窗口暂停写入、排空在途任务，停旧 API 和 Worker，备份数据库与迁移账本。确认配置和安装状态文件指向同一目标库，手动执行 `ainp-migrate status`、`ainp-migrate up`、`ainp-migrate status`，确认 0114 已应用，再同步切换 API、Worker、管理端和自建客户端。旧版请求只含 `protocol` 时无法创建或更新供应商。

`0114_provider_protocols.sql` 按租户和供应商 ID 将原协议写入所有部署，再将供应商协议转为单元素 JSON 数组并删除原列。供应商 ID、密文和 Alias 不变。新安装由 Host 建表并安装同样的检查与外键。没有自动合并重复行。合并配置时先给目标供应商增加协议，建立并验证新部署，逐一切换 Alias，核对旧引用后清空旧目录、停用并删除旧供应商。

回退前停写并导出增量。在隔离副本用 `psql -X -v ON_ERROR_STOP=1 -1 -f platform/migrations/down/0114_provider_protocols.sql` 演练。脚本锁表检查每个供应商只有一个协议且全部部署匹配，任何歧义都会中止。多协议数据应先由管理员拆分并迁移引用。脚本只还原结构和协议，无法恢复已删除的供应商或凭证。生产退版使用升级前协调备份和经核对的增量，或发布前向修复。迁移账本只支持前向升级，禁止手改账本或将旧程序直接连接新版库。

## Provider 与加密凭证

Provider 按 AuthContext 的 `tenant_id` 隔离。管理员提交的供应商凭证通过 framework-owned Credential Cipher（AES-256-GCM）加密后保存到 `credential_ciphertext`，供应商凭证不支持 `env:*` 引用。平台级 `credential_encryption_key` 必须是 32 字节随机密钥的 Base64，生产通过 `CREDENTIAL_ENCRYPTION_KEY` 注入，不得与 JWT Secret 共用；旧 AI 配置名仅保留一个明确弃用周期。

每次加密使用随机 nonce，并以 `tenant_id + provider_id` 作为 AAD，密文不能跨 Provider 搬用。API 只返回 `credential_configured`；不返回明文或密文。编辑 Provider 时凭证留空表示保留，填写表示重新加密。解密后的凭证只能存在于单次服务端发现/解析请求内存中，禁止进入 API、日志、审计或普通租户设置。

自定义 Endpoint 按业界通用方式填写带版本段的完整地址，例如 `https://api.openai.com/v1`、`https://ark.cn-beijing.volces.com/api/v3`。`framework/aimodel.NormalizeEndpoint` 保留已有版本段（`/v1`、`/api/v3` 等），历史仅填服务根域名（如 `https://api.example.com`）时自动补 `/v1`；Chat、图像、Embedding 与发现 Adapter 共用这一归一化，发现路径为 `{endpoint}/models`。Anthropic SDK 自行追加 `v1/messages`，`AnthropicEndpoint` 因此去掉末尾版本段，填 `https://api.anthropic.com` 或 `https://api.anthropic.com/v1` 均可。Endpoint 仅接受无 userinfo 的 HTTPS 公网地址；localhost、环回、私网、链路本地和不安全重定向均拒绝。发现请求固定超时、分页上限、响应体上限，错误只返回脱敏摘要。

`openrouter_image` 是独立图像协议：Endpoint 留空时使用 `https://openrouter.ai/api/v1`；自定义地址填写完整 API 版本根路径。其发现走 `/images/models`，把结构化 `supported_parameters` 保存为建议 `limits.image_parameters`。其他 Provider 的图像模型也可按 ID 从此全球目录取得建议，再按既有 LiteLLM 快照链降级。OpenRouter `endpoints` 字段只说明其自身路由，不用于推断上游供应商协议。管理员导入后已有的人工字段不随发现刷新而覆盖；启用 OpenRouter 图像 Deployment 必须有可用的图像参数元数据。

## Deployment 与能力

Deployment 是管理员确认后的本地模型资产。远端发现结果只是候选，不得自动创建或启用 Deployment；远端缺少类型/能力时 UI 必须要求管理员确认。手工模型同样必须声明类型、能力和限制。

稳定 model type：`chat`、`embedding`、`rerank`、`image`、`video`、`speech`、`audio`、`transcription`。`vision` 是 chat 输入能力，不是 model type。通用 modality/feature 的有效能力为：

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

## 语音合成与音频生成（#330）

供应商可同时勾选多个协议。两种新协议都不支持自动发现，也不需要额外配置字段。LiteLLM 快照可能缺少语音元数据，可直接调用模型目录的手动创建或批量导入接口。管理员填写远端 ID、部署代码、名称、协议、类型和下表能力，再启用并绑定 Alias。两种语音协议同时可用时须显式选择。旧的通用协议语音占位部署需改选兼容的协议和能力，升级不会自动迁移凭证或改绑 Alias。

| 类型 | 协议 | 必需输入和输出 | 必需特性 | 计量 |
| --- | --- | --- | --- | --- |
| speech | bailian_qwen_audio_tts | text → audio | speech_synthesis | input_characters |
| speech | bailian_tts | text → audio | speech_synthesis | input_characters |
| speech | ark_audio | text → audio | speech_synthesis | audio_duration_ms |
| audio | ark_audio | text → audio | audio_generation | audio_duration_ms |

示例部署可作为批量导入的单个 `items` 元素。保留供应商内远端 ID 唯一约束。如果同一方舟模型同时用于两种类型，可分别在两个供应商记录下建部署，或选用不同的实际推理接入点 ID。

```json
{
  "provider_id": "<已保存的供应商 ID>",
  "code": "qwen-voice",
  "display_name": "百炼语音",
  "remote_model_id": "qwen3-tts-flash",
  "protocol": "bailian_tts",
  "model_type": "speech",
  "capabilities": {
    "input_modalities": ["text"],
    "output_modalities": ["audio"],
    "features": ["speech_synthesis"]
  },
  "limits": {},
  "status": "enabled"
}
```

- 百炼使用 HTTPS 域名根，兼容地址的路径会被替换为原生多模态生成路径。单次最多 600 个字符，默认音色 Cherry、语言 Auto，返回 WAV。[百炼系统音色](https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u)按名称传入。
- 方舟使用含 `/api/v3` 的 HTTPS 地址，同步调用 `/contents/generations`。单次文本最多 10000 个字符，音频最长 6 分钟。语音合成必填[方舟豆包 TTS 2.0 音色 ID](https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1)，只传 ID，由适配器添加 `speaker://`。文生音频可在提示词之外指定预置音色，格式为 `speaker://ID`。协议可接收音频模态，本期不开放用户参考音频、音色注册或实时合成。
- 方舟默认 WAV，可选 mp3、pcm、ogg_opus。省略采样率时使用供应商默认值，前三种默认 44100 Hz，ogg_opus 仅支持 48000 Hz。语速、响度取 -50 至 100，音调取 -12 至 12。
- 租户设置 `ai.default_speech_model`、`ai.default_audio_model` 分别保存两种 Alias。公共方法要求调用方明确传入 Alias。`ai.audio_request_timeout_seconds` 统一控制生成和下载，默认 300 秒，范围 30–1800 秒。详见[设置系统](settings-system.md)和[调用示例](ai-model-runtime.md#同步音频生成)。

### 0115 升级和保护性回退

不新增环境变量。沿用上方维护窗口和协调备份流程，在 0114 基础上手动执行 `ainp-migrate status`、`ainp-migrate up`、`ainp-migrate status`，核实 0115 已应用再启动新版本。脚本替换 0013 的模型类型检查或补齐缺失的检查，允许既有 video 和新增 audio，放开两种调用模式并增加两个可空非负计量字段。旧记录不回填。新装库由 GORM 建立相同约束。

先停写并核对新增数据。仅在隔离副本执行 `psql -X -v ON_ERROR_STOP=1 -f platform/migrations/down/0115_audio_generation.sql` 演练。须先经设置管理清除新覆盖值和相关引用，移除新部署及供应商音频协议。出现新调用历史或计量值时脚本拒绝丢弃，保留视频类型修复。生产回退采用升级前应用与数据库协调备份并核对增量，或前向修复，禁止手工修改迁移账本。


### 语音指令（#342）

公共 `SpeechGenerateRequest` / `AudioGenerateRequest` 只使用 `Instruction`（JSON `instruction,omitempty`），不接受供应商字段名。用于自然语言控制情感、语速、风格或方言；空值不发上游，非空原样传递，不拼接到朗读文本或生成提示词。平台限制有效 UTF-8、最多 600 个 Unicode 字符；这是一项平台边界，不是供应商公布的限长。

| 协议与路由 | 上游字段 | 参数投影 | 计量 |
| --- | --- | --- | --- |
| `bailian_qwen_audio_tts` speech | `input.instruction` | 暴露，maxLength=600 | 仍只取报告的 input_characters |
| `bailian_tts` 的 `qwen-audio-` 前缀兼容路由 | `input.instruction` | 暴露，maxLength=600 | 同上 |
| `bailian_tts` 旧 Qwen3-TTS 契约 | 忽略，继续正常生成 | 不暴露 | 同上 |
| `ark_audio` speech / audio | 顶层 `instructions` | 暴露，maxLength=600 | 仍只取报告的 audio_duration_ms |

2026-12-22 核对：[百炼 Qwen-Audio-TTS HTTP API](https://help.aliyun.com/zh/model-studio/qwen-audio-tts-http-api) 明确 `input.instruction`；[指令控制指南](https://help.aliyun.com/zh/model-studio/qwen-tts#指令控制) 明确 Qwen-Audio 系列支持。指南中的 CosyVoice 100 字符及汉字加权规则不适用于本协议；Qwen-Audio 参数未声明限长。[旧 Qwen-TTS HTTP API](https://help.aliyun.com/zh/model-studio/qwen-tts-api) 未声明指令字段，依 Issue 决定忽略。[方舟指定文档](https://docs.volcengine.com/docs/82379/2862272) 当前正文及其官方 Markdown `https://docs.volcengine.com/docs/zh/ark/generate-audio-api.md` 未列 `instructions` 或其限长；此映射遵循 Issue #342 的明确方案，真实端点是否接受并生效必须由审查实测，wire 测试不能证明供应商支持。

指令与 text/prompt 一样属于用户内容，禁止写入 Invocation、finished Outbox、审计或运行日志；持久化任务载荷和工作流配置沿用现有用户内容保护，不增加账本字段。无新增环境变量、迁移或索引。发布时 API/Worker 一起升级；回退前停新任务并排空带 instruction 的在途任务，移除工作流 arguments/mapping 中的 instruction，再回退应用，保留已有附件和计量历史。验收及复现见 `platform/tests/audio-instruction-342.md`。

### 语音情绪标签（#343）

百炼 Qwen-Audio-TTS 与方舟豆包 TTS 都支持在 `text` 内联情绪/富语言标签（如 `[excited]`、`[laughing]`），但两家标签集不统一。平台只做轻量提示：**不解析、不校验、不映射、不建统一枚举**，`text`/`prompt` 原样透传到供应商；标签随文本透传，用错或不支持的标签由供应商忽略或原样朗读。情感/风格优先走 `instruction` 通用通道（见上节）。

- 参数投影 `GenerationModel.Parameters` 按当前协议在 `text`（语音合成）或 `prompt`（文生音频）标题内挂供应商标签文档链接与高频示例；copilot 安全边界仅放行下列公开文档 URL。
- 内置助手工具（`builtin:speech.synthesize` / `builtin:audio.generate`）与工作流 `MediaArguments` 的 `text`/`prompt` 描述同样给出透传说明、示例和 `x-ainp-doc-link`。
- 供应商标签表：[百炼情感与富语言标签](https://docs.bailian.console.aliyun.com/zh/model-studio/realtime-tts-user-guide.md)（`bailian_qwen_audio_tts` / `bailian_tts`）；[方舟豆包语音标签](https://docs.volcengine.com/docs/zh/doubao-voice/audio-emotion-tag-inline-best-practices.md)（`ark_audio`）。

无新增环境变量、迁移或索引。`wire` 测试断言含标签的 `text`/`prompt` 与输入逐字节一致，平台不改写。验收见 `platform/tests/audio-emotion-tag-343.md`。
