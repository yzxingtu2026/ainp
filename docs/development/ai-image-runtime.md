# AI Image Runtime

## 公开调用契约

下游业务只使用 `framework/aimodelruntime.ImageRuntime.Generate(ctx, ImageGenerateRequest)`。请求给出 `ModelAlias`、`Prompt`、可选参考图、`Size`、`AspectRatio`、`N`、`OutputFormat`、`TimeoutMS`；不传 Provider、远端模型 ID、API Key。响应 `Images` 包含字节与按文件签名识别的 `MediaType`（PNG、JPEG、WebP），不要根据扩展名猜类型。`Usage` 仅反映 Provider 明确返回的 token 计量，未报告时保持空值。

参考图可用 `ImageReference{Data: bytes, MediaType: "image/png"}` 或 base64 data URL。首期上限为 4 张、总计 20 MiB；Deployment 的 `limits.max_input_images` 可进一步收紧，0 表示使用平台上限。引用图片需要 Deployment 声明 `image` 输入模态；文生图仅要求 `text` 输入。响应图像仅在内存中返回，调用方自行按业务的附件或对象存储契约持久化。

## 配置与协议

模型别名必须在当前租户解析到 enabled 的 `model_type=image` Deployment，并具备 `image_generation` 特性和 `image` 输出模态。Provider 协议仅注册 `openai`、`openai_compatible`，其他协议 fail-closed。Provider/Deployment 变更与 Alias 重指向后，调用方无需改代码。

适配器发 JSON `POST {base_url}/images/generations`，请求 `response_format=b64_json`；兼容 URL 响应时用受限 HTTP 下载并校验图像签名。官方 OpenAI 未设置 Endpoint 时默认 `https://api.openai.com/v1`。兼容端点须把 `base_url` 设置为实际 API 版本根路径，例如方舟 `/api/v3`。图生图采用 SeedEdit 的同一 generations 端点 `image` 字段；单张为 data URL 字符串，多张为数组。官方 `/images/edits` multipart、OpenRouter 统一 Image API 与其他私有协议尚未注册；使用这些形态应返回可操作的配置/协议错误，不会自动重试或裁剪请求。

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

Provider 调用前建立 `ai_model_invocations` 的 `running` 行，`mode=image`。终态和 `ai.model_invocation.finished.v1` 通过同一事务写入，只存模型标识、安全分类、状态、时延、输入图片数量/字节和 Provider 报告的 Usage；禁止保存 Prompt、图片、凭证或原始响应。默认协议夹具与下游契约测试在 `platform/tests`。真实端点测试使用 `AINP_TEST_IMAGE_BASE_URL`、`AINP_TEST_IMAGE_MODEL`、`AINP_TEST_IMAGE_API_KEY`；可选 `AINP_TEST_IMAGE_EDIT_MODEL` 测图生图，变量未设置时跳过。密钥放 Gitea Actions Secrets，其他变量放 Variables，由 PM/运维注入审查工作流。
