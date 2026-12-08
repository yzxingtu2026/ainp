# 视频生成运行时

## 契约与边界

业务和下游模块只通过 `app.App.VideoRuntime`、模型 Alias 与 `framework/aimodelruntime.VideoGenerateRequest` 调用视频能力。请求意图只含 Prompt、参考图角色（`first_frame`、`last_frame`、`reference_image`）、分辨率、时长、画幅、音频和水印。任务型供应商的 draft、priority、callback 等私有开关不进入公共请求。

`VideoRuntime` 的 `Submit` 创建任务并返回任务 ID 与 Invocation ID；`Poll` 每次只查询一次，状态为 `queued`、`running`、`succeeded`、`failed`、`cancelled` 或 `expired`；`Fetch` 取得视频字节、媒体类型与 Usage。`RunVideoTask` 在运行时层串联三段，持有轮询间隔和截止时间，adapter 仅映射供应商协议并安全下载。后台任务执行器应从 `aimodelruntime.VideoTaskTimeout` 读取租户设置后调用它。默认 900 秒，可在管理端设置为 60–3600 秒；设置读取或类型异常必须失败，不得私自降级为默认值。

VideoAdapterRegistry 已注册独立协议 `ark_video`；未知协议直接失败。方舟视频与生图可使用同一端点、同一 API Key，但视频 Provider 须选择 `ark_video`。百炼 wan2.7 的真实 adapter 由 #99 接入。Deployment `config.video_profile` 可在网关场景显式钉为 `ark` 或 `bailian`。未识别的 host 仅允许公共保守集。显式传入 profile 不支持的意图时返回 `capability_not_supported`，不静默丢弃。模型解析强制租户、Provider 与 Deployment enabled、`model_type=video`、`video_generation`、视频输出及参考图输入能力。

## 方舟 Seedance（ark_video）

首期通过手动 Deployment 收录 Seedance 2.5、2.5-flash 和 2.0 系列，配置文本/图片输入、视频输出及 `video_generation`。Discovery 的 Seedance 名称识别只建议视频类型，不能替代管理员确认能力。端点使用带 `/api/v3` 的根路径，例如 `https://ark.cn-beijing.volces.com/api/v3`，统一归一化保留版本段，提交/查询路径为 `/contents/generations/tasks[/{id}]`。

`.volces.com` 自动识别 ark profile。代理方舟的网关必须在 Deployment `config` 设置 `video_profile: "ark"`。使用隐藏实际模型名称的 Endpoint ID 时，还须设置 `video_model_family` 为 `seedance-2.5`、`seedance-2.5-flash`、`seedance-2.0`、`seedance-2.0-fast` 或 `seedance-2.0-mini`；未知模型族 fail-closed。

| 模型档位 | resolution | duration |
| --- | --- | --- |
| Seedance 2.5 | 480p / 720p / 1080p / 4k | 4–30 秒，或 -1 智能 |
| Seedance 2.5-flash | 480p / 720p | 4–30 秒，或 -1 智能 |
| Seedance 2.0 | 480p / 720p / 1080p / 4k | 4–15 秒，或 -1 智能 |
| Seedance 2.0-fast / mini | 480p / 720p | 4–15 秒，或 -1 智能 |

未指定 duration（0）时沿用供应商默认值。ratio 接受 `16:9`、`4:3`、`1:1`、`3:4`、`9:16`、`21:9`、`adaptive`；2.5 首帧/首尾帧缺省补 `adaptive`，显式指定其他比例则拒绝并给出中文引导。`generate_audio` 默认显式发送 true，`watermark` 默认显式发送 false；保留调用方显式值。

参考图每张只接受 `Data` 字节、`DataURL`（小写 MIME 且与内容匹配）或 `URL`（HTTPS 公网）之一，按 `first_frame` / `last_frame` / `reference_image` 投影为 `content.image_url`。尾帧须搭配首帧，不可将 reference_image 与首尾帧混用。URL 和 data-URL 与字节一样不进入 JSON 持久化投影；调用方只从授权附件解析得到临时引用。首期不开放视频/音频参考、编辑、延长、draft、callback、tools、return_last_frame 等私有参数。

Poll 只查询一次；任务排队后的 `InvalidParameter.TaskTypeConstraint/TaskTypeMismatch` 等异步错误，与 HTTP 错误使用同一静态中文分类引导。真人人脸素材限制提示更换素材或使用方舟平台授权机制；`ModelNotOpen` 提示开通模型（余额 >200 元或符合要求的节省计划/资源包）；expired 提示重新提交。原始错误正文、签名 URL 不进入摘要或日志。

成功后立即 Fetch 下载，链接有效期 24 小时，2.5 系列最多下载 100 次；不得持久化 URL 或循环预下载。下载要求 HTTPS 公网、禁止重定向、不转发 Provider Authorization、上限 256 MiB，并检查 ISO BMFF 文件头。`output_format=mp4/mov` 分别返回 `video/mp4` / `video/quicktime`；2.0 未返回格式时按其固定 MP4 契约校验。`completion_tokens` 原值映射 output_tokens，input_tokens=0，total_tokens 沿用供应商或由 completion_tokens 补齐；可能包含最低计费用量，不得按时长重算 token 或同时当作秒计费。

协议依据：[创建任务](https://www.volcengine.com/docs/82379/1520757)、[查询任务](https://www.volcengine.com/docs/82379/1521309)、[错误码](https://ark.volcengine.com/region:cn-beijing/docs/error-codes)（2026-12-08 核实）。真实验收变量和命令见 `platform/tests/README.md`。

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

下游只导入公开的 `framework/aimodelruntime` 与 Host 组合 API。实际助手工具、附件投影和 detached 终态唤醒属于 #100。契约和方舟协议均有 fake 测试；真实端点通过显式环境变量启用。
