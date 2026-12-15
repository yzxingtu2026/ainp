# 视频生成运行时

## 契约与边界

业务和下游模块只通过 `app.App.VideoRuntime`、模型 Alias 与 `framework/aimodelruntime.VideoGenerateRequest` 调用视频能力。请求意图只含 Prompt、参考图角色（`first_frame`、`last_frame`、`reference_image`）、分辨率、时长、画幅、音频和水印。任务型供应商的 draft、priority、callback 等私有开关不进入公共请求。

`VideoRuntime` 的 `Submit` 创建任务并返回任务 ID 与 Invocation ID；`Poll` 每次只查询一次，状态为 `queued`、`running`、`succeeded`、`failed`、`cancelled` 或 `expired`；`Fetch` 取得视频字节、媒体类型与 Usage。`RunVideoTask` 在运行时层串联三段，持有轮询间隔和截止时间，adapter 仅映射供应商协议并安全下载。后台任务执行器应从 `aimodelruntime.VideoTaskTimeout` 读取租户设置后调用它。默认 900 秒，可在管理端设置为 60–3600 秒；设置读取或类型异常必须失败，不得私自降级为默认值。

VideoAdapterRegistry 已注册独立协议 `ark_video` 与 `dashscope_video`；未知协议直接失败。方舟视频与生图可使用同一端点、同一 API Key，但视频 Provider 须选择 `ark_video`；百炼视频需建立使用 `dashscope_video` 协议的 Provider，可复用生图 API Key 的值和域名（凭证仍经统一加密存储），不改变现有生图 Provider。`openai_compatible` 不声明视频能力，视频 Deployment 收录（含启用与别名绑定复核）时即拒绝并引导建立专用视频供应商，避免提交期才暴露协议不支持。Deployment `config.video_profile` 可在网关场景显式钉为 `ark` 或 `bailian`。未识别的 host 仅允许公共保守集。显式传入 profile 不支持的意图时返回 `capability_not_supported`，不静默丢弃。模型解析强制租户、Provider 与 Deployment enabled、`model_type=video`、`video_generation`、视频输出及参考图输入能力。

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

参考图每张只接受 `Data` 字节、`DataURL`（小写 MIME 且与内容匹配）或 `URL`（HTTPS 公网）之一，按 `first_frame` / `last_frame` / `reference_image` 投影为 `content.image_url`。方舟多图参考支持 1–9 张有序的 `reference_image`，部署的 `max_input_images` 可进一步收紧数量。尾帧须搭配首帧，独立参考图与首尾帧互斥。URL 和 data-URL 与字节一样不进入 JSON 持久化投影；调用方只从授权附件解析得到临时引用。首期不开放视频/音频参考、编辑、延长、draft、callback、tools、return_last_frame 等私有参数。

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

下游只导入公开的 `framework/aimodelruntime` 与 Host 组合 API。实际助手工具、附件投影和 detached 终态唤醒属于 #100。方舟协议用例见 `platform/tests/ai_ark_video*_test.go`，百炼协议用例见 `platform/tests/ai_dashscope_video*_test.go`；真实端点均通过显式环境变量启用。


## 百炼万相 wan2.7（dashscope_video）

首期手动创建 enabled 视频 Deployment（如 `wan2.7-t2v`、`wan2.7-i2v`，能力需显式声明 text/image 输入、video 输出、video_generation），再绑定 Alias。此协议不提供自动 Discovery；已有兼容协议的模型目录仍会按名称将 wan2.7-t2v/i2v 标为视频候选，能力未经确认时保持待人工补齐。不要把 wan2.6 及以前模型接到此新版协议。

适配器从 BaseURL 提取 HTTPS 域名根，去掉 `/compatible-mode/v1` 等路径，Submit 固定为 `/api/v1/services/aigc/video-generation/video-synthesis`，带 `X-DashScope-Async: enable`；Poll/Fetch 查询 `/api/v1/tasks/{task_id}`。支持 `dashscope.aliyuncs.com` 及北京、新加坡的 `ws-*.maas.aliyuncs.com` 域名。模型、Endpoint、API Key 必须属于同一地域；自定义网关须在 Deployment `config.video_profile` 钉为 `bailian`。

`resolution` 默认 1080P，仅支持 720P/1080P；`duration` 默认 5，范围 2–15 秒。文生视频 `ratio` 默认 16:9，可选 16:9、9:16、1:1、4:3、3:4；图生视频由首帧决定宽高比，不发送 ratio。水印默认显式 false。`prompt_extend` 沿用供应商默认 true，不显式发送；negative_prompt、seed、音频开关/音频素材、视频续写不进入首期意图层。

参考图使用 `VideoReference{Role, Data|DataURL|URL, MediaType}`，三种来源只能选一个；适配器映射为 `input.media[{type:first_frame|last_frame,url}]`。尾帧必须配首帧。内存/数据 URL 素材在调用前验证 JPEG/PNG/BMP/WEBP、240–8000px、宽高比 1:8～8:1、≤20MB；公网 HTTP(S) URL 经安全校验后交由供应商读取，远程图片规格由供应商验证。URL 和 DataURL 不参与 JSON 投影，不进入持久化事实。

PENDING/RUNNING/SUCCEEDED 分别映射 queued/running/succeeded；FAILED 映射 failed 并分类错误；CANCELED 映射 failed + cancelled；UNKNOWN 映射 expired + timeout，提示任务不存在或超过 24 小时有效期。未知状态 fail-closed。地域不一致、密钥无效、未开通/无权限、素材不符均返回受控中文引导，不透传原始响应。

Fetch 重新查询成功任务，立即从 `output.video_url` 下载 MP4（供应商固定 H.264，URL 有效期 24 小时），验证 HTTPS 公网地址、禁止重定向、不转发 API Key、限制 256MB 并检查 MP4 签名。不会把 URL 放入任务 Handle、日志或 Invocation；业务收到字节后应立即通过附件服务转存。`usage.duration` 是已合计的计费秒数，写入 `video_seconds`；`SR` 是 720/1080 分辨率档位，`video_count` 固定 1，均不得用作 Token 或时长乘数。

官方协议参考：[文生视频](https://help.aliyun.com/zh/model-studio/text-to-video-api-reference)、[图生视频（新版）](https://help.aliyun.com/zh/model-studio/image-to-video-general-api-reference)。

## 助手后台生成视频

租户在设置中选择 `ai.default_video_model.model_alias` 后，运营助手可使用 `builtin:video.generate`。这是需要逐次确认的付费后台工具。输入可引用本会话的首帧、尾帧图片 ID 与 revision，尾帧须搭配首帧。工具确认时读取 `ai.video_task_timeout_seconds` 并固定任务截止时间。独立 worker 重新鉴权，按租户当前别名解析模型、复核参考图，随后提交任务、轮询、下载并保存一个 MP4 或 QuickTime 附件。相同任务复用已保存的附件，worker 恢复时可继续轮询持久化的供应商任务。提交结果不明时任务失败，避免重复计费。

每个生成视频的上限为 **50 MiB**，与管理端播放器的整文件 Blob 上限一致。每个成功任务在对象存储占用一个原视频及一张封面图；生成缩略图期间，ffmpeg 需要一份最大 50 MiB 的临时源文件，并发数会相应放大临时磁盘占用。供应商下载阶段另有适配器的有界内存预算。上传策略的 `max_video_size_mb` 默认 50，普通文件默认 20；已有租户策略缺少视频字段时沿用原文件上限。

附件入库时从容器头读取时长和分辨率，消息中的 `output_video` 只保存 ID、revision、MIME、大小和已知的时长与分辨率。会话组装将其投影为短文本和 `content_kind=video` 的清单项。工作集、上下文估算和模型请求均无需打开视频或读取封面。完成通知复用 detached 任务的终态投递与幂等 follow-up，终态结果提供 `attachment_id` 和 `resource_refs` 供业务工具绑定。失败终态（failed/cancelled/timed_out）不在源 run 或更新的用户 run 仍活跃时插入通知；run 终态事务会扫描缺少 follow-up 的 detached 终态任务补投终态事件（已有 pending/failed 投递事件时跳过），会话空闲后由 follow-up 唤醒模型自然整理最终回复，唤醒不依赖 outbox 重试次数。完成终态保持运行中插通知的既有契约。参数/能力守卫失败时 `safe_summary` 保留受控中文引导（如 Seedance 2.5 首帧仅支持 adaptive），会话通知与后台任务弹窗优先展示该摘要，模型据此自主改对参数重试。任务列表投影 `followup_run_id`/`followup_status`；前端按 followup 状态签名持续跟踪（含晚于任务终态 tick 才诞生的续起 run），活跃期间增量刷新会话消息并接管 watcher，终态后停止，无需手动刷新页面。视频内容本身只能在前端授权附件播放器中查看。

## 工作流参数校验

[工作流字段矩阵](./workflow.md#工作流生成参数矩阵)复用方舟模型档位与百炼枚举。可用模式由参考图角色组合、图片输入能力和实际数量上限决定。百炼标准模型 ID `wan2.7-t2v` 仅展示文生视频，`wan2.7-i2v` 要求首帧；网关别名按已声明的输入能力投影。工作流显式检查首帧与比例冲突、独立参考图与首尾帧互斥，按指针传递音频和水印开关。助手工具仍只接受原有输入，工作流经同一视频任务执行逻辑完成提交、轮询、获取和附件存储。

工作流视频结果只保留[附件引用与实测字段](./workflow.md#生成结果和原文件交付)。容器时长从毫秒转换成秒。新保存时按视频轨时间基与采样时间表计算平均帧率，按轨道类型判断音轨，缺失时留空。已有封面通过同一附件的 thumb 变体引用，不新增首尾帧提取。供应商原始地址不存储、不交付，平台原文件链接单独鉴权签发。

## 工作流任务观察

`VideoGenerateRequest.Observe` 是可选的服务端同步回调，JSON、模型请求与 adapter 均不携带它。`RunVideoTask` 在 Submit 前等待提交意图写入，收到句柄后等待 `submitted` 写入再首次 Poll。后续仅在状态改变时通知，忽略生成中回退到排队的旧状态。Poll 同时返回供应商终态和错误时，先记录明确的失败、取消或过期。成功后先记录下载，再 Fetch。共享视频执行器在调用附件服务前记录保存阶段。观察失败立即停止后续步骤，运行时原有 Abort 和 Invocation 收尾路径仍生效。

工作流沿用 `VideoInvocationID(tenantID, taskID)` 和 `VideoAttachmentID(taskID)`，由 Workflow Worker 将节点运行 ID 注入平台 taskID。`VideoTaskHandle.TaskID` 专指供应商任务 ID。两者的核对方法、阶段图、迁移与查询权限见[工作流视频任务](./workflow.md#视频任务关联与异常核对)。助手不传观察回调，沿用原来的确认、超时、后台任务恢复和附件复用行为。

[三分镜验收记录](../guides/workflow-product-acceptance.md)按轮核对首帧原始字节、动态 Alias、整数秒数、显式关闭音频和水印、提交计数及附件顺序。测试替身的任务标识用于关联测试记录，费用以实际 Invocation 和供应商账单为准。
