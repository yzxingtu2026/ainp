# AI Image Runtime

## 助手生图与附件

租户管理员在 `ai.default_image_model` 选择启用的图像模型 Alias；助手生图工具在每次任务执行时读取当前租户设置，再由 ImageRuntime 按 `model_type=image` 和 `image_generation` 能力解析。缺少设置或模型不符合能力要求时失败，不回退到硬编码模型或其他租户。工具目录仅有 `builtin:image.generate`，可选布尔参数 `async` 默认 false：等待附件生成并返回附件 ID 后续跑；`async=true` 立即交还任务引用、完成当前 Invocation 并让对话继续，完成后向原会话注入图片消息、发站内通知并续起会话。执行器通过 `BackgroundTaskRequest.Mode` 覆盖 Definition 的默认 `wait`；交付按任务持久化的 `delivery_mode` 分支。工具仍声明 medium Risk、paid 副作用并要求确认，沿用三档确认策略；超时或失败不会自动重新发起付费生成。

兼容策略：旧 ID `builtin:image.generate_background` 是同一 Slot 的只读查找别名，不进入工具目录、搜索、新绑定或 Contract 必需位。历史 Scope/调用按旧 ID 仍路由到同一执行器，保留 detached 语义；同一 Scope 同时含新旧 ID 时只向模型投影新 ID。旧确认与 Handle 遇到 Schema 变化仍走既有 fail-closed 校验，不能借兼容别名绕过授权或重放付费调用。历史任务继续按已持久化的 delivery_mode 交付，不改写 canonical 消息、Agent Version 或任务。

本次是向后兼容的可选参数合并，能力兼容版本 `system.operations@1.0.0`、历史 `2.2.0` 兼容 Contract 与默认 Slot 保持有效；两份 Contract 的 RequiredToolSelectors 均只保留 ToolID，继续采用 `managed-fields` reconcile，不改租户补充指令和不可变 Version。工具 SchemaVersion 升为 2，基础 Prompt 独立升级至 2.7.0。部署须同时升级 API 与独立 worker，并按现有 `ai.agent_builtin_reconcile` / 工具目录 rebuild 流程刷新托管字段与目录。无新增环境变量。

参考图只传 `attachment_id` 与 `revision`，必须已出现在当前会话的 canonical 消息中；入队前和 worker 执行时均由 `AIAssetResolver` 重新鉴权并校验版本。生成图由服务端 `CreateGenerated` 写入通用附件，任务 ID 派生确定性附件 ID 供重试幂等；工具结果的 `ResourceRefs` 使用 `attachment:<id>`，业务工具用该 ID 调用通用附件 bind。图片字节和模型密钥不得写入任务摘要、消息、Outbox 或日志。服务端生成的图片附件会按 MIME 进入现有缩略图 outbox/job。

## 公开调用契约

下游业务只使用 `framework/aimodelruntime.ImageRuntime.Generate(ctx, ImageGenerateRequest)`。请求给出 `ModelAlias`、`Prompt`、可选参考图、`Size`、`AspectRatio`、`N`、`OutputFormat`、`TimeoutMS`；不传 Provider、远端模型 ID、API Key。响应 `Images` 包含字节与按内容识别的 `MediaType`（PNG、JPEG、WebP、SVG），并校验 OpenRouter 返回的 `media_type`；不要根据扩展名猜类型。`Usage` 仅反映 Provider 明确返回的计量，未报告时保持空值；OpenRouter 的 `usage.cost` 以十进制 USD 字符串返回并落库。

参考图可用 `ImageReference{Data: bytes, MediaType: "image/png"}` 或 base64 data URL。OpenRouter 全局上限 16 张，其他协议仍为 4 张；总计 20 MiB。Deployment 的 `limits.max_input_images` 可进一步收紧；OpenRouter 还必须满足模型目录 `input_references` 范围。引用图片需要 Deployment 声明 `image` 输入模态；文生图仅要求 `text` 输入。响应图像仅在内存中返回，调用方自行按业务的附件或对象存储契约持久化。

## 配置与协议

模型别名必须在当前租户解析到 enabled 的 `model_type=image` Deployment，并具备 `image_generation` 特性和 `image` 输出模态。Provider 协议注册 `openai`、`openai_compatible`、`openrouter_image`；其他协议 fail-closed。Provider/Deployment 变更与 Alias 重指向后，调用方无需改代码。

`openai` 和 `openai_compatible` 适配器发 JSON `POST {endpoint}/images/generations`，请求 `response_format=b64_json`；兼容 URL 响应时用受限 HTTP 下载并校验图像签名。Endpoint 遵循 Provider 统一契约（带版本段的完整地址，见 ai-model-providers.md）：`aimodel.NormalizeEndpoint` 保留已有版本段（`/v1`、火山方舟 `/api/v3` 等），历史仅填服务根域名时自动补 `/v1`，与聊天适配器保持一致；官方 OpenAI 未设置 Endpoint 时默认 `https://api.openai.com/v1`。图生图采用 SeedEdit 的同一 generations 端点 `image` 字段；单张为 data URL 字符串，多张为数组。官方 `/images/edits` multipart 与其他私有协议尚未注册；使用这些形态应返回可操作的配置/协议错误，不会自动重试或裁剪请求。

`openrouter_image` 适配器发 JSON `POST {base_url}/images`，默认根路径 `https://openrouter.ai/api/v1`。请求 `Size` 映射为 `resolution`，参考图映射为 `input_references: [{"type":"image_url","image_url":{"url":"data:..."}}]`；`AspectRatio`、`N`、`OutputFormat` 映射到同名参数。部署须保存发现所得的 `limits.image_parameters`（枚举或数值范围）；缺失的能力、超范围的值和参考图数量会在请求前失败，并提示改用受支持的值或模型。`provider.options`、聊天生图和流式预览均未接入。

## 意图—契约—线映射

图像请求只表达跨供应商意图：`Prompt`、`References`、`Size`、`AspectRatio`、`N`、`OutputFormat`、`Background`（`auto`/`transparent`/`opaque`）、`Watermark`（`*bool`）。供应商私有开关（`prompt_extend`、`enable_thinking`、`negative_prompt`、`seed`、`sequential_image_generation`、`layer_decomposition`）不进意图层。

generations 系适配器（`openai`、`openai_compatible`）在发请求前按 `imageProfile` 过滤意图，profile 由 Endpoint 识别：host 以 `.volces.com` 结尾 → `ark`；host 以 `.aliyuncs.com` 结尾且 path 含 `/compatible-mode`（覆盖 dashscope 与 workspace maas 两种域名）→ `bailian`；其余 → `openai` 公共集。中转站代理已知供应商时，Deployment `config.image_profile` 可显式钉住（`openai`/`ark`/`bailian`），模型目录表单提供该选择。

| 意图 | openai（默认） | ark | bailian |
| --- | --- | --- | --- |
| `N` | 发 | 不发（>1 拒绝） | 发 |
| `Size` | 发，`*` 归一为 `x` | 同左 | 同左 |
| `AspectRatio` | 不发（仅 OpenRouter 图像协议使用） | 不发 | 不发 |
| `OutputFormat` | png/jpeg/webp | png/jpeg，webp 拒绝 | 固定 png：请求 png 时不发，其他值拒绝 |
| `Background` | 发 | 发 | 不发（非 auto 拒绝） |
| `Watermark` | 不发 | **显式发，默认 false** | **显式发，默认 false** |

规则：profile 未声明的可选意图静默丢弃，让供应商用自身默认；调用方显式给出且与契约冲突的值返回 `capability_not_supported`，由业务侧转成中文恢复引导。新增供应商 = 注册适配器 + 一份 profile 表，业务层与工具层不改。

OpenRouter 专用目录取 `GET /api/v1/images/models` 的 `supported_parameters`、输入/输出模态及参考图上限。目录来源标记为 `openrouter`；缺少有效结构化元数据时按现有 LiteLLM 快照链降级，仍缺失则只给编辑引导。非 OpenRouter Provider 的图像模型也可通过同一全球目录匹配获得能力建议。导入只创建新 Deployment，刷新发现不会覆盖已有人工字段。OpenRouter 启用 Deployment 前必须补齐 `image_parameters`。目录 `endpoints` 仅描述 OpenRouter 自身的供应路由，不用于建议上游协议。

`RuntimeError` 提供 `Category`、`Stage`、`Retryable`。请求、能力、协议、认证与无效响应为永久错误；超时、429 与 5xx 等临时故障可重试。业务遵守 `Retryable`，不要重试确定性 4xx。

## 下游宿主注入

沿用 recommendation 的宿主装配方式，在自有模块 `Register(*app.App)` 中读取 `app.ImageRuntime`，注入自有 Service。模块只导入公开的 `platform/framework/aimodelruntime` 和公开 Host API，不导入 `platform/internal/*` 或 AI 模块内部包。

```go
func (m *Module) Register(a *app.App) error {
    m.images = a.ImageRuntime
    return nil
}

func (s *Service) GenerateProductImage(ctx context.Context, alias, prompt string) ([]aimodelruntime.GeneratedImage, error) {
    result, err := s.images.Generate(ctx, aimodelruntime.ImageGenerateRequest{
        ModelAlias: alias, Prompt: prompt, N: 1,
    })
    if err != nil { return nil, err }
    return result.Images, nil
}
```

## 调用事实与测试

Provider 调用前建立 `ai_model_invocations` 的 `running` 行，`mode=image`。终态和 `ai.model_invocation.finished.v1` 通过同一事务写入，只存模型标识、安全分类、状态、时延、输入图片数量/字节和 Provider 报告的 Usage；`cost_usd` 使用 PostgreSQL `numeric` 保留 OpenRouter 精确值。禁止保存 Prompt、图片、凭证或原始响应。默认协议夹具与下游契约测试在 `platform/tests`。真实兼容端点测试使用 `AINP_TEST_IMAGE_BASE_URL`、`AINP_TEST_IMAGE_MODEL`、`AINP_TEST_IMAGE_API_KEY`；可选 `AINP_TEST_IMAGE_EDIT_MODEL` 测图生图。OpenRouter 测试使用 `AINP_TEST_OPENROUTER_API_KEY`、`AINP_TEST_OPENROUTER_IMAGE_MODEL`，模型支持参考图时再测图生图。变量未设置时跳过。密钥放 Gitea Actions Secrets，其他变量放 Variables，由 PM/运维注入审查工作流。

## 工作流参数校验

`aimodelruntime.ProjectGeneration` 从实际图像 profile 或 OpenRouter 参数目录生成[工作流字段矩阵](./workflow.md#工作流生成参数矩阵)。工作流在调用前拒绝适配器会丢弃的显式字段。助手的默认模型、单图和确认策略保持原样。工作流通过共享的生成与存储函数按顺序保存返回图片，首张沿用原任务标识，后续图片按任务标识与序号派生附件 ID。已部分保存时禁止以首张代替整批或自动重复付费。

`ImageGenerateRequest.AllowFewer` 是内部执行策略，不参与 JSON 序列化。工作流开启该策略，OpenAI 兼容与 OpenRouter 图片适配器、Invocation 收口和工作流使用同一个 `CheckImageCount`。请求 N 张时，1 到 N 张的响应按实际数量计入工作流结果，保留供应商报告的用量和费用。空响应归为 `response_mismatch`，阶段为 `empty_response`。助手和其他默认调用方仍然要求恰好 N 张。工作流不因供应商少返回、保存失败或调用状态未知自动补发付费请求。

工作流与助手共用附件 ID 派生、图片校验、超时配置和保存函数，各自决定重试及结果交付。工作流按返回顺序保留附件 ID、版本、实际格式、字节数与解码头尺寸。复用已保存图片时按原图读取，避免采用模型预览的尺寸。现有协议的远端下载地址只用于适配器取回字节。仅能重新取得并授权外传原始地址的协议可按[工作流交付契约](./workflow.md#生成结果和原文件交付)即时提供来源，禁止把原始响应或 URL 写入 Invocation 或工作流快照。

[商品分镜示例](../guides/workflow-product-video.md)在每轮生图时展开 `$item/photos`。第二轮按正面、细节顺序核对两张原图的摘要，首轮和末轮复用同一张正面图。单轮只生成一张图片，作为本轮视频首帧。
