# 视频生成运行时

## 契约与边界

业务和下游模块只通过 `app.App.VideoRuntime`、模型 Alias 与 `framework/aimodelruntime.VideoGenerateRequest` 调用视频能力。请求意图只含 Prompt、参考图角色（`first_frame`、`last_frame`、`reference_image`）、分辨率、时长、画幅、音频和水印。任务型供应商的 draft、priority、callback 等私有开关不进入公共请求。

`VideoRuntime` 的 `Submit` 创建任务并返回任务 ID 与 Invocation ID；`Poll` 每次只查询一次，状态为 `queued`、`running`、`succeeded`、`failed` 或 `expired`；`Fetch` 取得视频字节、媒体类型与 Usage。`RunVideoTask` 在运行时层串联三段，持有轮询间隔和截止时间，adapter 仅映射供应商协议并安全下载。后台任务执行器应从 `aimodelruntime.VideoTaskTimeout` 读取租户设置后调用它。默认 900 秒，可在管理端设置为 60–3600 秒；设置读取或类型异常必须失败，不得私自降级为默认值。

当前只注册空的 VideoAdapterRegistry。它使未知协议直接失败；方舟 Seedance 与百炼 wan2.7 的真实 adapter 分别由 #98、#99 接入。两者沿用现有 `openai_compatible` Provider、凭证和域名，`config.video_profile` 可在网关场景显式钉为 `ark` 或 `bailian`。未识别的 host 仅允许公共保守集。显式传入 profile 不支持的意图时返回 `capability_not_supported`，不静默丢弃。模型解析强制租户、Provider 与 Deployment enabled、`model_type=video`、`video_generation`、视频输出及参考图输入能力。

## 计量与产物

`Submit` 前建立 `mode=video` Invocation；成功 `Fetch` 或失败终态会同事务写终态与 `ai.model_invocation.finished.v1`。Token Usage 沿用 `input_tokens`、`output_tokens`、`total_tokens`；按时长计费写 `video_seconds`。Invocation、事件与日志只保留安全摘要和计量，不存 Prompt、凭证、原始供应商响应或视频字节。长任务的遗留 Invocation 恢复窗口为 65 分钟，覆盖设置允许的最长 60 分钟。

视频字节只从 `Fetch` 流向 `app.App.CreateGeneratedVideo`，写入附件后只向助手或模型投影附件 ID 和文本。不得将视频字节、base64、视频 URL 或视频内容 Part 放入模型上下文；首期也不把视频首帧缩略图喂模型。

## 下游消费示例

```go
timeout, err := aimodelruntime.VideoTaskTimeout(ctx, application.SettingValues)
if err != nil { return err }
response, err := aimodelruntime.RunVideoTask(ctx, application.VideoRuntime,
    aimodelruntime.VideoGenerateRequest{ModelAlias: alias, Prompt: prompt}, timeout, 3*time.Second)
if err != nil { return err }
attachmentID, revision, err := application.CreateGeneratedVideo(ctx, "", "generated.mp4", response.MediaType, response.Data)
// 后续只持久化 / 返回 attachmentID 与 revision。
```

下游只导入公开的 `framework/aimodelruntime` 与 Host 组合 API。实际助手工具、附件投影和 detached 终态唤醒属于 #100。本基座以 fake adapter 做契约验证；真实端点验收属于 #98/#99。
