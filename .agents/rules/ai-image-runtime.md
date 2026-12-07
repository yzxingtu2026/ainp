# AI Image Runtime 硬约束

- 业务只通过 `framework/aimodelruntime.ImageRuntime` 和模型别名调用图像能力，不直连供应商，也不保存模型凭证。
- Resolver 必须验证租户、enabled、`model_type=image`、`image_generation`、图像输出及图生图输入模态；未知协议 fail-closed。
- 图像响应按签名识别 media_type，不依赖文件扩展名；产物不写入 Invocation 或 Outbox。
- Adapter 仅做协议互转和安全下载，不做业务裁剪或重试循环；首期图生图仅支持 SeedEdit generations 的 `image` 字段。
- `mode=image` 的 Invocation 终态与 `ai.model_invocation.finished.v1` 同事务，日志不得含凭证、Prompt、图片或 Provider 原始响应。
- 测试统一放 `platform/tests`，真实端点缺少环境变量时跳过。详规见 `docs/development/ai-image-runtime.md`。
