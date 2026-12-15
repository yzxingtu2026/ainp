# 上传商品图和宣传要求，生成三段视频

[导入图](../../platform/tests/testdata/workflow/product/agent-graph.json) · [商品正面图](../../platform/tests/testdata/workflow/product/product.png) · [细节图](../../platform/tests/testdata/workflow/product/detail.png) · [一期媒体样例](workflow-product-video.md)

## 导入与本地选择

1. 在测试租户新建工作流。用已认证的工作区客户端向 `POST /api/v1/workflows/create` 提交下列命令的 JSON 输出，携带本次创建独有的 `Idempotency-Key`。已有同名工作流时换一个新编码。该操作创建草稿。
2. 打开「分析商品图」，把 `fake-chat` 换成本租户已启用的视觉、流式、工具调用模型。保留只读工具「附件上传策略」，模型用它核对素材格式。上传权限、工具和模型都按创建者与触发者当前授权执行。
3. 在「撰写营销文案」选择本租户可见、已发布的文案智能体及具体版本。样例占位为 `product-copy` 第 1 版。若需要检索品牌资料，可在该节点选择有权读取、索引就绪且该智能体已绑定的知识库；默认留空即可。选库会改变实际检索与调用计数。
4. 在「编排三条分镜」选择本地文本模型，保留导演输出结构；在迭代体分别选择图片、视频 Alias。示例的 `image-b` 支持文生图与关闭水印，`ark` 支持首帧、4/5/6 秒和关闭水印、音频。两个节点已声明费用授权；本次验收使用替身，连接实际收费服务前需另获授权。
5. 保存并重开草稿。在「试运行」的素材选择器上传商品图，输入宣传要求，例如「为日出纹样咖啡杯创作晨间短片」。单节点调试可选「分析商品图」并使用相同输入。正式运行需先发布并启用。

```sh
jq '{code:"product-agent-story",name:"商品智能体短片",enabled:true,graph_json:.}' \
  platform/tests/testdata/workflow/product/agent-graph.json
```

分析节点读取上传图片和要求；文案节点消费分析文本；导演消费文案并返回 `structured.scenes`。迭代按数组顺序将每项的 `image_prompt` 送给生图节点，视频节点同时读取该项的 `video_prompt`、`duration` 与本轮生成的首帧。结束节点输出 `frames[i]`、`clips[i]` 和 `durations[i]`。上传者无需填写分镜、附件 ID 或变量路径。点击历史中的媒体可预览或申请原件链接，按返回附件版本比对下载摘要。短期链接仅在下载时使用。

## 二期验收记录

2026-12-15，基线 `main@04890ccb`。商品素材、分镜回答和媒体均为合成夹具。模型替身通过本地 HTTP/SSE 返回工具调用及最终文本。下表的「模拟通过」指实际运行测试得到的计数，无法据此评价真实模型的创作质量或价格。

| 验收点 | 本轮证据与结果 |
| --- | --- |
| 商品到三段素材 | 模拟通过。ProductAgentGraph 运行导入图、Eino 适配器、图文输入、导演结构校验、迭代引擎及生成服务。4 次聊天、1 次授权策略工具替身、3 次生图、视频 Submit/Poll/Fetch 各 3 次。按下表逐条核对提示、首帧字节和输出版本。 |
| 结构错误 | 模拟通过。把导演答案换成错误类型，聊天 4 次、工具替身 1 次，生图、Submit、Poll、Fetch 均为 0。 |
| 明细与计量 | 模拟通过。一次回报输入 19、输出 7 Token，另三次无计量。组件测试覆盖已报零值、缺失成本、当前 Run 切换及私有字段排除。真实读权限、运行中展示与费用账本需分进程及浏览器复验。 |
| 附件、工具撤权、模型失效与取消 | 权限、模型目标变更与循环取消的无库回归通过。ProductAgentStops 在隔离库内于首轮模型响应时注入撤权、停用或取消，检查无下游生成及终态重复投递；本地跳过。 |
| 视频结果未知与重投 | VideoFailureWindows 模拟提交、轮询、下载、保存后的四处进程退出，通过。每项任务总提交 1 次；结果未知时保留核对状态。外部任务可能继续执行，禁止新建任务探测。数据库任务与 Invocation 关联待复验。 |
| 草稿、调试、发布及下载 | ProductAgentAcrossProcesses 复用 HTTP 服务和独立 Worker，检查三种入口、工具步骤与 Invocation、其它主体隔离、原件字节和重复投递。本地缺少隔离 PostgreSQL/Redis，跳过。浏览器上传、播放、当前运行截图待补。 |
| 自主长任务 | AgentAutonomousTurns 对独立 Job 和工作流节点的时限配置运行相同的 Eino 负载：各 106 轮、105 次工具执行、11 次有效压缩、11,448 个模型轮次 Token（压缩调用另计），超过 2,000 Token 窗口；模拟时钟推进 742 秒。AgentLongRunParity 另从真实会话和工作流入口检查持久化结果，本地跳过。单次模型请求保护 300 秒、工作流 Job 一小时、独立 Agent Job 24 小时。此次无跨 Job 续跑交付。 |

| 下标 | 图像提示 | 视频运镜 | 生成首帧 SHA-256 前缀 | 视频时长 / SHA-256 前缀 |
| --- | --- | --- | --- | --- |
| 0 | 晨光中的咖啡杯 | 镜头推进 | 0734edcbca19 | 4 秒 / 7234ef17a627 |
| 1 | 杯口升起热气 | 缓慢环绕 | 09c9a510c558 | 5 秒 / b0dd1dbd752c |
| 2 | 杯身纹理特写 | 平稳拉远 | 62c9d5b293b2 | 6 秒 / a97399566608 |

### 上游证据

| 交付 | 已合入版本与当时的审查记录 |
| --- | --- |
| A 双模式与自主执行 | [PR #263](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/263) · `59810d05` · 固定版本、自定义、取消、长任务及[运行历史截图](https://gitea.yzxingtu.cn/attachments/8f343fcf-d502-4a99-9bf6-bc41efffeea1) |
| B 图文、知识与隔离 | [PR #272](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/272) · `8f7da450` · 图文版本、知识来源、双租户回归及[选择器截图](https://gitea.yzxingtu.cn/attachments/dc5c999b-1760-4209-ad9f-7d0eb5724dcc) |
| C 结构化输出 | [PR #269](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/269) · `a146c52b` · 类型不符拦截、旧版兼容及[分镜级联截图](https://gitea.yzxingtu.cn/attachments/2b918011-65d0-405f-95f3-e0c53ff351c2) |
| 一期媒体 | [PR #271](https://gitea.yzxingtu.cn/yzxingtu/ainp/pulls/271) · `26d733d2` · 原件下载、视频播放及一期组合验收 |

**里程碑暂不收口。** 本地前端 typecheck、oxlint、ESLint、工作流测试通过，ESLint 有 179 条警告。隔离服务和新版浏览器证据应补在本单 PR，链接上游截图仅追溯对应版本。完整复跑命令见[测试说明](../../platform/tests/README.md#商品分镜工作流)。
