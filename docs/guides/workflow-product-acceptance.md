# 工作流 AIGC 一期验收记录

2026-12-15 · [里程碑 60](https://gitea.yzxingtu.cn/yzxingtu/ainp/milestone/60) · [交付单 #253](https://gitea.yzxingtu.cn/yzxingtu/ainp/issues/253) · 基线 `main@8179c719` · [导入与操作](./workflow-product-video.md)

**结论为暂不验收，保留里程碑。** 本次在模型替身下跑通了编排与媒体处理，另用 Vue 组件测试验证表单和画布。尚缺同一模板在全新工作区的浏览器、隔离数据库和分进程联调实测。未调用付费模型，无真实账单。下面的通过项仅限标明的验证层。

## 三轮演示记录

[输入文本](../../platform/tests/testdata/workflow/product/shots.json)与[工作流图](../../platform/tests/testdata/workflow/product/graph.json)经真实 Go 编译器、迭代引擎、参数绑定、生成服务及内存附件替身执行。图片与视频替身逐次核对 Alias、完整多行提示、关闭开关、参考图字节及顺序。视频接收的是本轮生图结果。返回值是预制 PNG 和可解码的无声 H.264 MP4，不能据此判断真实模型的画面一致性。

| 下标 / 模拟视频任务 | 场景与运镜 | 参考图版本 | 生成首帧版本 | 视频版本 | 实测秒数 | 生图 / Submit / Poll / Fetch |
| --- | --- | --- | --- | --- | ---: | --- |
| 0 / `clip-0` | 晨光全景，推近 | db593d5e0b4d | 0734edcbca19 | 7234ef17a627 | 4 | 1 / 1 / 1 / 1 |
| 1 / `clip-1` | 杯身特写，右移 | db593d5e0b4d → c251ffdbaebc | 09c9a510c558 | b0dd1dbd752c | 5 | 1 / 1 / 1 / 1 |
| 2 / `clip-2` | 暮色全景，拉远 | db593d5e0b4d | 62c9d5b293b2 | a97399566608 | 6 | 1 / 1 / 1 / 1 |

表内取 SHA-256 前 12 位。[实测输出 JSON](../../platform/tests/testdata/workflow/product/result.json)保留完整版本、模拟附件标识和文件大小，离线测试逐次比对。标识只在此夹具内有效，不能用于其他租户。FFmpeg 完整解码三段 480×480、24 fps 视频，顺序为 96、120、144 帧。

- 观察到每轮 `submitting → submitted → downloading → saving`。替身首次轮询即成功，无排队和生成中事件。独立 Worker 另需验证落库后追加的 `completed` 和终态耗时。
- 用 `VideoAttachmentID(模拟任务)` 逐轮核对素材。真实关联以 Run、父 NodeRun、下标、视频 NodeRun 为准。核账使用持久化的 Invocation、供应商任务和附件版本。模板测试不写供应商计量账本，费用未知，不能按片长换算或记为零元。

## 能力矩阵与追溯

下表提交为已合入 PR 的分支头。PR 链接内有当时的测试、审查与截图。每行同时给出本次复验覆盖和缺口。

| 项目 | PR / 提交 | 本次结果与边界 |
| --- | --- | --- |
| A #244 提示词 | [#254](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/254) `81ae85b3` | 通过。TemplateMultilinePrompt、editor.test.ts 复验 #232/#242 的跨节点插值、关闭抽屉与重开。未做桌面输入法测试 |
| B #245 素材绑定 | [#260](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/260) `82e2cec6` | 通过。MediaOrderedBindings、MediaAuthorizationAndRevisions、模板越级引用拒绝。版本链接生命周期待数据库复验 |
| C #246 模型参数 | [#255](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/255) `58019c38` | 通过。GenerationCatalog、GenerationAliasBinding、generation.test.ts 核对动态别名与显式 false。真实模型能力需按租户重查 |
| D #249 生图 | [#264](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/264) `e419fafd` | 通过。ProductStory 消费 1/2/1 张参考图。MediaMeasuredImages 实际迭代 1/2/4 张生成结果，ImageBatchRecovery 验证部分写入。真实存储待复验 |
| E #251 视频 | [#268](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/268) `8697f4ea` | 通过。VideoGenerationModes、ProductStory 核对首帧、首尾帧和多图参考顺序。无真实供应商结果 |
| F #247 交付 | [#261](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/261) `7b588da4` | 通过。MediaDeliveryAndRefresh、MediaVideoAndLegacy 验证重签、拒绝与旧 ID。实际下载和持久化扫描待复验 |
| G #250 防重复提交 | [#265](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/265) `aefb3f3b`、[补齐 #267](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/267) `593863c2` | 通过。VideoFailureWindows 使用独立子进程和文件检查点。数据库任务与 Invocation 关联待复验 |
| H #248 手动输入 | [#262](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/262) `491dac37` | 通过。ManualInputContract、ManualMedia、manual-media.test.ts 复验 #212 的输入声明与三轮素材选择。实际上传待复验 |
| I #252 进度与预览 | [#270](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/270) `5b253c92` | 通过。video-stage、media-preview、iteration、run-panel 组件与逻辑回归。三段连续浏览器播放待复验 |
| J #253 组合交付 | 本目录操作手册与测试夹具 | **阻塞**。#195/#196 迭代执行、画布往返、输入和结束映射通过。正式发布运行、草稿、单节点调试、下载与浏览器组合验收仍需实测 |

可选 Agent 脚本见 [#269](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/269) `a146c52b`。AgentStoryboard 已复跑，主图不依赖 Agent，也不改变助手授权、预算或审批。#203 未重启。

## 故障与兼容性

| 场景 | 结果 | 实测或待核对事项 |
| --- | --- | --- |
| 缺图、细节图版本变化、第三条时长传字符串 | 通过 | 全部在入场校验拒绝，生图和视频调用均为 0。单节点能力冲突与缺授权另由 GenerationRejectsBeforePayment、ImageInvalidInputsNeverGenerate、VideoInvalidSourcesNeverSubmit 覆盖。后续节点运行时才发现的错误不会撤销前面已产生的费用 |
| 第二条视频下载失败 | 通过 | 下标 1 报错，首条已保存，第三条未启动。生图、提交、轮询、下载各 2 次，错误不含注入的签名标记 |
| 视频提交返回、首次轮询、下载、保存后强制退出 | 通过 | VideoFailureWindows 四个子进程分别中断。每个逻辑任务重投后总 Submit 均为 1，只有已保存窗口能复用附件，其他停止待核对。首次轮询前已有任务句柄 |
| 第三张图片写入失败、少图与空响应 | 通过 | 批量 4 张保留第 1、2、4 张并失败，恢复仍只调用 1 次。少返回按实收计数，空响应失败 |
| 撤权、过期、旧图 | 通过 | 拒绝无权或旧版本的新签发，过期可重签。已签发的短期凭据受原 TTL 约束。ImageRequestMapping 验证仅 prompt 的旧图沿用默认模型和首图 ID，旧历史可按 attachment_id 读取 |
| 泄漏检查 | 通过 | 导出重新加载、结果和错误检查通过。MediaDeliveryIsolation 校验日志与检查点无签名标记。真实表、审计和历史扫描待复验 |
| 实库重复投递、正式发布、单节点与草稿 | **阻塞** | ProductAcrossProcesses、VideoPostgresAcrossProcesses、VideoPostgresAttempts、MediaPersistenceIntegration 等本次 SKIP。需隔离 PostgreSQL 和 Redis |
| 全新工作区浏览器交付 | **阻塞** | 本次未启动浏览器。须补同一模板的上传、发布、运行、播放、授权原件与撤权证据 |

## 浏览器证据与复跑

已核对前置 PR 的浏览器记录，包含 [#262 上传](https://gitea.yzxingtu.cn/attachments/5c0b943b-ce72-40e6-afba-d5e392979c7a)、[#262 草稿成功](https://gitea.yzxingtu.cn/attachments/42065269-3610-470d-bc46-cf4e7e727157)、[#270 阶段历史](https://gitea.yzxingtu.cn/attachments/4f0764bd-054c-47ac-b503-1c44b9f92b64)、[#270 授权视频播放](https://gitea.yzxingtu.cn/attachments/b66db641-e01f-4e4c-8cae-ad9cff1c06c4) 和 [#270 失败轮次](https://gitea.yzxingtu.cn/attachments/2861926d-f7f2-4491-b344-2c7b02689bd2)。这些记录只证明对应组件当时的行为。

本次 `go test -json ./tests -run '^TestWorkflow' -skip 'Live' -count=1` 顶层 90 通过、43 跳过、0 失败，另有子用例跳过。前端 35 个 Vitest 文件共 286 项、Node 79 项通过，工作流静态检查、附件预览、类型检查和 lint 通过，ESLint 有 179 条既有警告。详见[复跑命令与夹具边界](../../platform/tests/README.md#商品分镜工作流)。

补验时按手册在隔离工作区记录三种来源各自的 Run 和固定版本、每轮调用数与任务关联。对三段视频分别验证播放器能解码、时长、下载文件摘要和撤权后再次申请失败。保留脱敏截图及计数，不能截取地址栏中的临时链接、网络凭据或请求头。关键项通过并补录结果后再判定里程碑。
