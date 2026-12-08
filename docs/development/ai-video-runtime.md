# 视频生成运行时

## 契约与边界

业务和下游模块只通过 `app.App.VideoRuntime`、模型 Alias 与 `framework/aimodelruntime.VideoGenerateRequest` 调用视频能力。请求意图只含 Prompt、参考图角色（`first_frame`、`last_frame`、`reference_image`）、分辨率、时长、画幅、音频和水印。任务型供应商的 draft、priority、callback 等私有开关不进入公共请求。

`VideoRuntime` 的 `Submit` 创建任务并返回任务 ID 与 Invocation ID；`Poll` 每次只查询一次，状态为 `queued`、`running`、`succeeded`、`failed` 或 `expired`；`Fetch` 取得视频字节、媒体类型与 Usage。`RunVideoTask` 在运行时层串联三段，持有轮询间隔和截止时间，adapter 仅映射供应商协议并安全下载。后台任务执行器应从 `aimodelruntime.VideoTaskTimeout` 读取租户设置后调用它。默认 900 秒，可在管理端设置为 60–3600 秒；设置读取或类型异常必须失败，不得私自降级为默认值。

VideoAdapterRegistry 已注册百炼 wan2.7 的 `dashscope_video` 协议，未知协议直接失败。百炼视频需建立使用该协议的 Provider，可复用生图 API Key 的值和域名（凭证仍经统一加密存储），不改变现有生图 Provider。方舟 Seedance 由 #98 接入。`config.video_profile` 可在网关场景显式钉为 `ark` 或 `bailian`。未识别的 host 仅允许公共保守集。显式传入 profile 不支持的意图时返回 `capability_not_supported`，不静默丢弃。模型解析强制租户、Provider 与 Deployment enabled、`model_type=video`、`video_generation`、视频输出及参考图输入能力。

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

下游只导入公开的 `framework/aimodelruntime` 与 Host 组合 API。实际助手工具、附件投影和 detached 终态唤醒属于 #100。百炼协议和真实端点用例见 `platform/tests/ai_dashscope_video*_test.go`；方舟验收属于 #98。


## 百炼万相 wan2.7（dashscope_video）

首期手动创建 enabled 视频 Deployment（如 `wan2.7-t2v`、`wan2.7-i2v`，能力需显式声明 text/image 输入、video 输出、video_generation），再绑定 Alias。此协议不提供自动 Discovery；已有兼容协议的模型目录仍会按名称将 wan2.7-t2v/i2v 标为视频候选，能力未经确认时保持待人工补齐。不要把 wan2.6 及以前模型接到此新版协议。

适配器从 BaseURL 提取 HTTPS 域名根，去掉 `/compatible-mode/v1` 等路径，Submit 固定为 `/api/v1/services/aigc/video-generation/video-synthesis`，带 `X-DashScope-Async: enable`；Poll/Fetch 查询 `/api/v1/tasks/{task_id}`。支持 `dashscope.aliyuncs.com` 及北京、新加坡的 `ws-*.maas.aliyuncs.com` 域名。模型、Endpoint、API Key 必须属于同一地域；自定义网关须在 Deployment `config.video_profile` 钉为 `bailian`。

`resolution` 默认 1080P，仅支持 720P/1080P；`duration` 默认 5，范围 2–15 秒。文生视频 `ratio` 默认 16:9，可选 16:9、9:16、1:1、4:3、3:4；图生视频由首帧决定宽高比，不发送 ratio。水印默认显式 false。`prompt_extend` 沿用供应商默认 true，不显式发送；negative_prompt、seed、音频开关/音频素材、视频续写不进入首期意图层。

参考图使用 `VideoReference{Role, Data|DataURL|URL, MediaType}`，三种来源只能选一个；适配器映射为 `input.media[{type:first_frame|last_frame,url}]`。尾帧必须配首帧。内存/数据 URL 素材在调用前验证 JPEG/PNG/BMP/WEBP、240–8000px、宽高比 1:8～8:1、≤20MB；公网 HTTP(S) URL 经安全校验后交由供应商读取，远程图片规格由供应商验证。URL 和 DataURL 不参与 JSON 投影，不进入持久化事实。

PENDING/RUNNING/SUCCEEDED 分别映射 queued/running/succeeded；FAILED 映射 failed 并分类错误；CANCELED 映射 failed + cancelled；UNKNOWN 映射 expired + timeout，提示任务不存在或超过 24 小时有效期。未知状态 fail-closed。地域不一致、密钥无效、未开通/无权限、素材不符均返回受控中文引导，不透传原始响应。

Fetch 重新查询成功任务，立即从 `output.video_url` 下载 MP4（供应商固定 H.264，URL 有效期 24 小时），验证 HTTPS 公网地址、禁止重定向、不转发 API Key、限制 256MB 并检查 MP4 签名。不会把 URL 放入任务 Handle、日志或 Invocation；业务收到字节后应立即通过附件服务转存。`usage.duration` 是已合计的计费秒数，写入 `video_seconds`；`SR` 是 720/1080 分辨率档位，`video_count` 固定 1，均不得用作 Token 或时长乘数。

官方协议参考：[文生视频](https://help.aliyun.com/zh/model-studio/text-to-video-api-reference)、[图生视频（新版）](https://help.aliyun.com/zh/model-studio/image-to-video-general-api-reference)。
