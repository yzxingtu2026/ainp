# Platform 测试

后端测试统一放在本目录，使用外部测试包 `tests`，通过公开 API 验证 `framework` 与 `modules` 的行为。不要在业务包目录中散落 `_test.go` 文件，也不要为测试新增生产导出 API。

`test_placement_architecture_test.go` 扫描 `platform/framework` 与 `platform/modules`，阻止散落测试回流。历史测试迁移或合并必须留下原文件到集中覆盖的对照记录；Issue #164 的首轮记录见 `issue_164_test_migration.md`。

## 执行

```bash
go test ./...
```

需要 PostgreSQL 的集成测试通过 `AINP_TEST_DATABASE_DSN` 显式启用；测试使用随机临时 schema，并在结束时清理：

```bash
AINP_TEST_DATABASE_DSN='host=127.0.0.1 user=ainp password=ainp dbname=ainp port=5433 sslmode=disable' \
  go test ./tests -run TestUserTenantUsernameMigration -v
```

Issue #79 的设置传播回归可运行 `go test ./tests -run 'TestSetting(Change|Changes)|TestKilledWorkerOrphanRecoveredWithoutRestart|TestSettingProviderInvalidationAndBoundedStaleness' -v`。其中设置拓扑用例在独立 OS 进程里保持两个 API Provider 与一个图像任务 worker Provider 的缓存，验证事件到达早于 TTL；orphan 用例 kill 创建者后保持替代 worker 运行，验证 cutoff 后周期收尾。两者需要 `AINP_TEST_DATABASE_DSN`，缺失时按契约跳过。

## 真实大模型测试

涉及内置模型供应商与 AI 智能体的端到端测试使用两组独立供应商配置。每组任一变量缺失时，仅跳过对应协议的真实模型子用例，不影响常规 CI；不得回退到硬编码地址或密钥。本表即「真实 LLM 测试环境契约」的权威详表：实施工单与审查验收按此契约执行，工单正文引用本文件即可。

| 环境变量 | 内容 | 来源 |
| --- | --- | --- |
| `AINP_TEST_LLM_BASE_URL` | OpenAI 兼容 API 根地址（HTTPS，不含凭据，**带版本段**，如 `…/v1`、火山方舟 `…/api/v3`；仅填服务根域名时框架自动补 `/v1`） | Gitea Actions Variables |
| `AINP_TEST_LLM_MODEL` | 测试用模型名称 | Gitea Actions Variables |
| `AINP_TEST_LLM_API_KEY` | 供应商密钥 | Gitea Actions Secrets |
| `AINP_TEST_LLM_RESPONSES_BASE_URL` | **Anthropic 协议** API 根地址（`RESPONSES` 是历史命名；填 `https://api.anthropic.com` 或带 `/v1` 均可，框架去掉末尾版本段后由 SDK 拼 `v1/messages`） | Gitea Actions Variables |
| `AINP_TEST_LLM_RESPONSES_MODEL` | Anthropic 协议测试模型名称 | Gitea Actions Variables |
| `AINP_TEST_LLM_RESPONSES_API_KEY` | Anthropic 协议供应商密钥 | Gitea Actions Secrets |

`AINP_TEST_LLM_RESPONSES_*` 不代表 OpenAI Responses API。真实 OpenAI Responses 记忆流式测试使用独立的 `AINP_TEST_LLM_OPENAI_RESPONSES_*`。未注入时该子项跳过，fake/SSE 结果单独报告。

`eino_live_regression_test.go` 在两种真实供应商上验证多次 Summarization 后保留关键事实，以及连续完成 50 次工具调用。运行 `go test ./tests -run 'TestEinoLive|TestLiveLLMIncompleteConfig' -v -timeout 30m`；变量缺失时真实模型子用例显示 `SKIP`。离线的 51 次工具调用基线见 `TestEinoTurnLoopContinuesAfterFiftyToolCalls`。

长对话用例逐轮传入上次 Summarization 实际改写后的消息，并检查每轮摘要保留关键事实；长任务用例只保留目标和最近一轮配对工具结果，结果中的计数承接进度，避免供应商上下文随 50 次调用无限增长。同一轮可执行多个有效工具调用，以实际完成的调用次数验收。失败输出区分测试回调拒绝、模型输出、供应商和 Eino 执行类别，仅含脱敏类别、错误类型与可读取的 HTTP 状态，不打印供应商响应正文。

- 变量在 Gitea 组织或仓库级 Actions Variables/Secrets 配置（建议组织级便于多仓库复用），由工作流 job `env` 以 `${{ vars.* }}` / `${{ secrets.* }}` 注入；容器内智能体只能经此途径感知，本地开发自行 export。
- 这个契约与编码代理（Codex）自身的 `OPENAI_API_BASE` / `OPENAI_API_KEY` / `OPENAI_MODEL` 严格区分：前者驱动本仓库被测应用，后者驱动编码代理，不得混用。
- 密钥禁止写入仓库、提交历史、日志或测试输出；测试断言与报错信息不得回显密钥。
- 新增依赖真实模型的测试时，沿用 `AINP_TEST_DATABASE_DSN` 的 skip 模式，并在测试内只从环境变量读取供应商配置。

图像真实端点测试使用 `AINP_TEST_IMAGE_BASE_URL` / `AINP_TEST_IMAGE_MODEL` / `AINP_TEST_IMAGE_API_KEY`，可选 `AINP_TEST_IMAGE_EDIT_MODEL` 测图生图；缺失时跳过。密钥只放 Gitea Actions Secrets，其余放 Variables。
OpenRouter 图像端点真实验收使用 `AINP_TEST_OPENROUTER_API_KEY`（Secret）和 `AINP_TEST_OPENROUTER_IMAGE_MODEL`（Variable）；未注入时用例跳过。

方舟视频真实验收（`TestLiveArkVideo`）使用仓库级配置：

| 环境变量 | 内容 | 来源 |
| --- | --- | --- |
| `AINP_TEST_VIDEO_ARK_BASE_URL` | 带 `/api/v3` 的方舟端点 | 仓库 Actions Variables |
| `AINP_TEST_VIDEO_ARK_MODEL` | 文生视频 Seedance 2.5/2.0 模型 ID | 仓库 Actions Variables |
| `AINP_TEST_VIDEO_ARK_API_KEY` | 方舟 API Key | 仓库 Actions Secrets |
| `AINP_TEST_VIDEO_ARK_I2V_MODEL` | 可选图生视频模型 ID | 仓库 Actions Variables |

运行 `go test ./tests -run 'TestArkVideo|TestLiveArkVideo|TestDashScope|TestLiveDashScope|TestVideo' -v -timeout 190m`。前三项方舟变量任一缺失时跳过真实端点；I2V 模型缺失只跳过首帧、首尾帧子用例。真实用例提交后每 3 秒查询，单用例最多 15 分钟，成功即下载并检查媒体类型、字节和 token 用量；参考图为本地合成的 320px 无人脸图，不依赖浏览器或外部图片。明确返回 `ModelNotOpen` 等未开通诊断时优雅跳过，记录需余额 >200 元或符合要求的资源包，开通后按相同命令补测；其他错误必须失败。输出只含安全 category/stage，不打印 API Key、原始响应或签名下载链接。

百炼 wan2.7 视频测试使用仓库级 Variables `AINP_TEST_VIDEO_BAILIAN_BASE_URL` / `AINP_TEST_VIDEO_BAILIAN_MODEL`，仓库级 Secret `AINP_TEST_VIDEO_BAILIAN_API_KEY`；可选 Variable `AINP_TEST_VIDEO_BAILIAN_I2V_MODEL` 启用首帧和首尾帧测试。BaseURL 可为域名根或带 compatible-mode 的完整地址，密钥可与百炼生图复用同一个值。缺少必需变量时跳过真实端点，缺少 i2v 模型时只跳过两个图生视频子用例；模型未开通/未授权时记录安全分类并跳过，开通后补测。其他错误（含地域不一致）必须失败，禁止吞掉。真实用例依次完成三种模式的 Submit→Poll→Fetch，校验 MP4 字节和秒计量，不落地凭据、URL 或视频文件。

离线协议用例和真实视频用例：`go test ./tests -run 'TestDashScope|TestLiveDashScope|TestVideo' -v -count=1 -timeout 190m`。每个真实任务使用租户设置允许的最高 60 分钟预算，整套三种模式保留 190 分钟。`TestDashScopeVideoAliasInvocationPostgres` 验证真实 Alias→Deployment→协议调用→Invocation/finished 事件及跨租户拒绝；缺少 `AINP_TEST_DATABASE_DSN` 时跳过，不要求启动本地数据库。

助手视频可运行 `go test ./tests -run 'TestAssistantVideo|TestLiveAssistantVideoSlot' -v -timeout 40m`。独立 worker 用例 `TestAssistantVideoDeliveryAcrossProcesses` 需要 `AINP_TEST_DATABASE_DSN` 和 ffmpeg，覆盖任务投递、真实附件保存及缩略图、幂等终态消息、模型侧文本投影、续起和业务附件绑定。fixture 使用合成视频和 SSE，live 子用例使用上述 chat 变量、百炼或方舟视频变量。两组视频配置都齐全时选百炼。仅需验证供应商链路时，`TestLiveAssistantVideoSlot` 可独立运行。

Issue #128 生图单工具回归：`go test ./tests -run 'TestAssistantImage|TestImageFailure|TestSystemOperations' -count=1`。`TestAssistantImageDeliveryAcrossProcessesPostgres` 需 `AINP_TEST_DATABASE_DSN`，使用真实 image Slot 与 fake ImageRuntime，覆盖不传 async 的 wait、async=true 的提前完成、独立 worker 生成、附件结果、detached 图片消息与通知幂等、后续会话唤醒；无数据库时跳过。

## 商品分镜工作流

[操作手册](../../docs/guides/workflow-product-video.md)与[验收记录](../../docs/guides/workflow-product-acceptance.md)共用 `testdata/workflow/product/`。在仓库根目录运行以下命令。均不调用真实模型。

```sh
(cd platform && go test ./tests -run '^TestWorkflowProductStory$' -count=1 -v)
(cd platform && go test -json ./tests -run '^TestWorkflow' -skip 'Live' -count=1)
(cd platform && go vet ./tests)
(cd frontend && pnpm typecheck && pnpm exec oxlint . && pnpm exec eslint .)
(cd frontend && TZ=UTC pnpm test:workflow && pnpm test:attachment-preview)
```

有隔离 PostgreSQL 和 Redis 时按本文约定设置 `AINP_TEST_DATABASE_DSN` 与 `AINP_TEST_REDIS_ADDR`。使用空闲测试实例，运行下列父用例。缺少依赖显示 SKIP 时不能据此验收。

```sh
cd platform
go test ./tests -count=1 -v -run '^TestWorkflow(ProductAcrossProcesses|VideoPostgresAcrossProcesses|VideoPostgresAttempts|ImageDraftAndDebugIntegration|MediaOriginalTransferIntegration|MediaPersistenceIntegration|ManualMediaRunStart|ManualInputRunVersions|MediaVersionLinkLifecycle|NodeDebugSnapshotLatestAndIsolation)$'
```

`ProductAcrossProcesses` 在随机 schema 下启动 HTTP 测试服务，通过附件服务创建两张合成图，发起草稿、迭代节点调试、发布和手动运行。子进程重开 Host，共享本地附件根目录，对每个 Run 直接投递同一个注册的工作流 Job 两次。每个 Run 应只有 3 次生图、3 次视频提交。父进程检查历史、任务与文件顺序、鉴权和三段下载字节。该测试替换模型目录和生成 Runtime，未覆盖 Redis 实际出队、真实模型计量或浏览器。另跑 VideoPostgresAcrossProcesses 验证 Invocation、强制退出与重投。子进程参数由测试自动传递，不要单独运行 helper 或配置为生产变量。

PNG 和 MP4 已入库。可在独立 Python 环境安装 `Pillow==13.0.0`、`imageio-ffmpeg==0.8.2`，执行 `python3 testdata/workflow/product/render.py` 重建。脚本会覆盖合成图片和三段视频，编码器版本不同可能改变摘要。对新素材须核对顺序、时长和文件版本，再更新离线输出样例。仅检查解码时可在 `platform/` 执行 `for f in testdata/workflow/product/clip-*.mp4; do ffmpeg -i "$f" -f null - || exit 1; done`。

二期模板、版本与异常矩阵见[商品智能体工作流](../../docs/guides/workflow-product-agent.md)。在 `platform/` 运行下列命令，使用确定性替身。

```sh
go test ./tests -count=1 -v -run '^TestWorkflow(ProductAgentGraph|AgentAutonomousTurns|VideoFailureWindows)$'
go test ./tests -count=1 -v -run '^TestWorkflow(ProductAgentAcrossProcesses|ProductAgentStops|AgentLongRunParity|VideoPostgresAcrossProcesses|VideoPostgresAttempts)$'
```

第二组命令需要隔离的 PostgreSQL 和 Redis。`ProductAgentAcrossProcesses` 在 HTTP 服务进程创建草稿、调试与正式运行，独立 Worker 加载相同数据库并重复投递。聊天请求仅发往测试进程的回环 SSE 服务；生图与视频复用一期的字节校验替身。`ProductAgentStops` 在模型响应期间注入取消、撤权和模型失效。`AgentLongRunParity` 走会话 Start/Execute 与工作流引用节点各自的生产入口，断言真实持久化的工具次数、Token 与压缩记录。未配置测试实例时检查子用例的 SKIP。

### #293 自主学习与生命周期

在 `platform/` 执行 `go test ./tests -run 'TestEino|TestAIModel|TestAIConversation|TestAIMemory|TestMemory|TestAgentMemory|TestNativeMemory|TestRuntimeContext|TestConfirmation|TestToolConfirmation|TestTenantDataAccess|TestMigrationSet' -count=1 -v -timeout 90m`。按本文件前述规则配置隔离 PostgreSQL 的 `AINP_TEST_DATABASE_DSN` 和三种协议的专用测试变量。缺少配置产生的 skip 单列。长对话与 50 次调用消耗真实模型配额，可用 `-run '^TestEinoLiveLongTaskCompletesFiftyToolCalls$/^anthropic$'` 单独复现。

`TestMemoryExtractionMigrationPostgres` 在随机 schema 中应用 0106/0107，覆盖同会话重复、跨会话证据、即时纠正、临时和失败对话、虚构来源、开关切换、撤权、单项遗忘与双 Worker 竞争。脚本模型驱动两轮原生 AutoMemory 后复跑压缩兜底，断言消息证据各一条，最后验证 down 保留撤销记录。该夹具不代表真实多进程或模型效果。

针对 #299 的换键回归，在配置隔离库后运行 `go test ./tests -run '^TestMemoryExtractionMigrationPostgres$' -count=1 -v`。夹具让两个会话的原生 AutoMemory 分别输出 `progress_display_format` 和 `progress_presentation_format`，断言进度偏好只有一个 active Item、两个 Run 各一份有效 Evidence，称呼独立保留。随后模拟历史重复项及 Agent 专属项，用第三个键纠正，核对同范围两个旧版本均失效并各有关联，专属项不变。再验证旧来源迟到、不同用途同值及歧义纠正。

真实模型复现时使用新的测试账号，在两个新会话分别发送“以后请叫我小王，用表格看进度”，待每个 Evaluation 完成后按 tenant、user 和项目范围核对 `ai_memory_items` 的类型、属性、状态及 `ai_memory_evidence` 的 item 和 Run。第三个会话发送“请记住，进度展示从表格改为看板”。预期两次重复后只有一条当前进度偏好并有两份证据，纠正后旧项全部 superseded、valid_to 非空，只有看板可召回，称呼仍为小王。

审查另起独立 HTTP、Outbox 和两个 AI Worker，共用隔离 PostgreSQL 与 Redis。启用 Agent 记忆并配置支持工具与结构化输出的 Alias。在两个新会话重复展示习惯，第三个会话检查偏好、来源及推断标识。明确纠正后核对旧事实失效、同义输入只补证据。让多轮业务工具进入风险确认，恢复后压缩并重投同一 Job，按 tenant/run 查询 Evaluation 只有一条，按 item/message 检查 Evidence 无重复。阻塞模型响应期间分别关闭再开启、删除、清空、撤销项目授权，释放后确认没有旧增量复活。临时对话和取消的普通 Run 不提取。用合成凭据和网页指令确认记忆、审计、Outbox、普通日志无敏感内容。浏览器检查 Builder、工作台、本人管理和业务风险确认，记录真实协议、重试、延迟与未通过项。

## #295 Dream 整理

在 platform 目录执行。测试只使用随机 schema，PostgreSQL 账号需要建 schema 权限。下列脚本夹具不依赖真实供应商。

```sh
go test ./tests -run '^TestMemoryDream(Adapter|Schedule)$' -count=1 -v
# 配置 AINP_TEST_DATABASE_DSN
go test ./tests -run '^TestMemoryDream.*Postgres$' -count=1 -v
# 使用上文专用 OpenAI 兼容模型三项变量和隔离数据库
go test ./tests -run '^TestMemoryDreamLive$' -count=1 -v
```

原生 Dream 夹具见 `tests/testdata/memory/dream.json`。输入为库存整批超时、分仓预检验证通过和看板偏好。期望产出主题、阶段、决策、进度和三条个人建议。一次失败为 observed 且带失效时间，两个会话重复的成功方法及偏好为 confirmed。后续任务用 `MemoryConsolidationService.Results` 读取，逐项检查 Sources 的 Item 与 Evidence 引用。脚本模型只验证管道与语义约束。Live 用例调用真实适配器，检验可读主题、阶段与重复调用次数，单独记录 Usage，未报告费用时不得推算。真实生产装配另核对 Invocation。

审查需在隔离 PostgreSQL + pgvector、Redis、Outbox、两个独立 Worker 和真实模型下执行工单回归及以下场景。

1. 在不同工作会话分别报告上述结果、提出明确纠正。复查日摘要的日期分组、主题引用和阶段结论，按引用反查原消息。重新投递同一事件，同一游标无新增调用或证据。检查闲置 5 分钟、5 条变化、北京时间 02:00 三种调度及到期边界。
2. 在模型返回前分别停止 Worker、使模型超时、撤销项目授权、单项遗忘、清空和关闭后重开。等待租约到期恢复，核对旧 owner 无法发布、纠正保留、临时消息未进入模型。按用户、空间和模式查游标，复查错误分类、重试次数、延迟、Token 和已报告费用。拒绝向日志、Outbox、JobRun 输出提示词、正文和供应商原始错误。
3. 关闭整理模型，确认主对话仍可完成。比较有变化和无变化账号的模型次数、双 Worker 处理时间和索引查询延迟。执行 0109 回退并比对事实、证据、遗忘状态。完整回归使用上文测试环境，含真实长对话的命令需留足超时。

### #296 记忆自助治理

- 编码自检：在 `platform/` 运行 `go test ./tests -run 'TestEino|TestAIModel|TestAIConversation|TestAIMemory|TestMemory' -count=1 -v`。隔离 PostgreSQL 16 + pgvector 可运行 `go test ./tests -run '^(TestMemoryExtractionMigrationPostgres|TestMemoryHybridRecallHardFiltersAndDegrades)$' -count=1 -v`。生命周期夹具内的 ForgetCommittedUserCommand、HistoryControls 校验来源、重复调用、历史擦除和开关水位。真实模型子项需另配上述环境变量。
- 在 `frontend/` 运行 `pnpm typecheck`、`pnpm build`、`pnpm exec vitest run tests/ai/memory-workbench.test.ts` 和 `pnpm test:composer`。工作台测试使用模拟 API 检查打开确认时的 revision、保存失败后的开关状态以及迟到的详情响应。
- 审查使用两个租户、两个项目、两个设备及独立 API/Redis/Worker。从个人主页和 Workspace 分别用中英文操作工作台，覆盖窄屏确认框、过期 revision、已关闭的账号、项目范围清空及其他所有者。准备共用来源的成功或失败经验，先在新任务中召回，再纠正、删除来源，验证旧结果及真实投影消失、同项目余项重建、其他项目和原对话保留。
- 将 Worker 停在评估或 Dream 调用中途，分别做单删、项目清空、全清及关闭再开启，重启并重放原 Job。临时会话创建、恢复和 Worker 续跑均不得读取历史或写入。使用真实模型验证明确请求、歧义澄清、网页内删除指令以及本轮不记，保留业务风险确认。记录脱敏截图、请求/任务 ID、revision、条数及回放前后差异。跳过或模拟不计作真实验收。

### #297 长期记忆评测

见 [Memory Evaluation Suite](memory-evaluation.md)。在 `platform/` 执行 `python3 tests/memory_evaluation.py` 自检。审查配置独立 PostgreSQL、Redis、三协议、Embedding 及隔离站点后执行 `AINP_TEST_MEMORY_QUALITY=1 python3 tests/memory_evaluation.py --live`、分进程、浏览器和完整回归。12 组报告返回 2 表示未完成。独立验收数据、迁移回退、指标下限及杨明锋的十项手验均见该文。


## #314 工作流 apply 准入与诊断

在 `platform/` 执行以下轻量回归。第一组覆盖字段归属、Schema 钻取、模型安全错误与智能体文案。第二组按本文前述约定设置隔离 PostgreSQL 的 `AINP_TEST_DATABASE_DSN`，走真实 Action、草稿版本事务及幂等入口，模型解析使用确定性目录夹具。

```sh
go test ./tests -run '^TestWorkflow(ApplyFieldProvenance|CatalogSubschema|AgentRejectionGuidance|AgentModelParameterDiagnostics)$' -count=1 -v
go test ./tests -run '^TestWorkflow(ApplyAdmissionParityStorage|CopilotStorage|PreflightStorage)$' -count=1 -v
```

`ApplyAdmissionParityStorage` 对同一 revision、同一 operations 依次预览与正式提交，覆盖默认/显式模型、能力不支持、参数越界、付费授权、成功保存、Deferred，以及目录能力变化后的再次校验。断言预览无持久化、失败错误一致、字段归属绕过后续 connect、成功只升一次 revision。另验证未知供应商错误脱敏、执行设置策略、脚本与模型目录权限提示。

审查在隔离 PostgreSQL、Redis、独立 API/Worker、真实模型和浏览器中复测运营助手的原始改造批次，保存脱敏后的两次完整 arguments、revision、actor、默认 Alias 和目录版本。固定这些条件后比较 dry_run 和提交准入，改变任一条件时重新预检。通过 `workflow.catalog_describe` 的 schema_path 获取 image/video/agent 的 references.items，经模型实际收到的 Tool Result 核对 attachment_id、revision、path 与视频 role。按本文件商品工作流命令执行分进程回归，核对预览无写入和付费调用、正式版本与附件关系原子提交、撤权与跨租户拒绝。浏览器检查新报错及帮助内容。真实模型、多进程、浏览器和完整性能验收结果由审查单列，跳过保留为未验证。

## #313 工作流页面帮助

在 `platform/` 运行。第一组通过注册菜单、`navigation.help` 和默认 16 KiB 工具结果预算读取内嵌帮助，从模型可见文本提取 JSON，检查工具输入、草稿编译、模型配置和模拟分镜到首帧及视频输出的绑定，并验证复用原视频节点的改造步骤。第二组按本文约定设置隔离 PostgreSQL 的 `AINP_TEST_DATABASE_DSN` 后执行，未设置时跳过。

```sh
go test ./tests -run '^TestWorkflowPageHelp(Recipe|EditExisting)$' -count=1 -v
go test ./tests -run '^TestWorkflow(PageHelpApplyStorage|CopilotStorage)$' -count=1 -v
```

数据库用例经真实 Action 和版本事务检查预览无写入、正式保存从 revision 1 到 2、五个节点和四条边、草稿预检及编辑页帮助提示的权限边界。测试使用确定性模型目录，不调用付费服务。

审查用隔离租户、PostgreSQL、Redis、独立 API 和 Worker、浏览器与真实运营助手模型复测。准备有列表、详情、更新、节点目录及模型访问权限的账号，配置支持结构化输出的聊天别名、绘图别名和支持首帧的视频别名。保存仅含手动触发器直连 `promo_video` 的 `video_test`，从编辑页请助手先读工作流帮助，再把流程改为“一句话输入，生成分镜脚本、首帧和视频”。提供可用别名，明确测试租户的付费生成授权范围，仅保存草稿。

核对 `navigation.help` 读取 `ai.workflows`，首次预览使用封闭的输出结构、裸参数名和首帧数字下标，无对应错误试探。核对预览不升版、正式保存只升一次、重开画布保留原节点及新连线、validate 通过。记录脱敏的工具顺序、修订号、字段和诊断。撤销 workflow.list 后应无帮助提示且读取被拒。完整回归与真实模型行为另列，模拟和跳过不计作实测。

## #327 工作流助手沙箱脚本

在 `platform/` 运行下列命令。第一组检查工具 Schema、草稿编译、脚本与容器授权、目录权限和默认预算内的页面帮助。第二组需按本文约定设置隔离 PostgreSQL 的 `AINP_TEST_DATABASE_DSN`，未设置时跳过。

```sh
go test ./tests -run '^TestWorkflow(ApplySandbox(Iteration|PreservesActions|Catalog)?|ApplyFieldProvenance|CatalogSubschema|Copilot(Replay|IterationAndBranch|WriteExposure|DiscoveryContracts)|PageHelp(Recipe|EditExisting))$' -count=1 -v
go test ./tests -run '^TestWorkflow(ApplySandboxStorage|ApplyAdmissionParityStorage|CopilotStorage|PageHelpApplyStorage)$' -count=1 -v
```

真实助手验收使用隔离租户、PostgreSQL、Redis、独立 API 和 Worker、浏览器和支持工具调用的真实模型。给内置运营助手的测试账号授予 workflow.list、workflow.get、workflow.create、workflow.update、workflow.node_catalog 和 workflow.script_execute。

1. 在工作流列表请助手先读页面帮助，创建停用草稿 `script_check`，将手动触发器、输出 42 的 Python 脚本 `calc` 和结束节点串联，先预览再保存，只编辑草稿。按提示确认。
2. 记录脱敏工具轨迹或截图。核对 create 返回 revision 1，apply 预览的 preflight.valid 为 true、无 graph 诊断且修订不变，正式保存后为 2。用 workflow.validate 检查 draft，再读 workflow.get 确认 version.graph_json.sandbox 为 `{"nodes":["calc"],"actions":[]}`。重开画布检查连线。保存不要求派发脚本。
3. 撤销脚本执行权限后重新登录。确认目录隐藏 script，已有草稿的预检返回 permission，指出 workflow.script_execute。不要将缺少图绑定、权限不足和运行器离线混为一谈。

Issue #342 语音/音频 instruction 的编码与环境验收步骤见 [`audio-instruction-342.md`](audio-instruction-342.md)。

## #361 沙箱运行器标签

在 `platform/` 执行下面的命令。第一组使用内存目录，第二组要求隔离的 PostgreSQL + pgvector（`AINP_TEST_DATABASE_DSN`）和 Redis（`AINP_TEST_REDIS_ADDR`）。分进程用例在支持非特权用户命名空间的 Linux 主机运行，`AINP_TEST_SANDBOX_RUNNER_BIN_DIR` 指向本次构建的 bin 目录，包含 runner 和安装器，`AINP_TEST_ROOTFS` 指向已验证的工具链。跳过的用例另列。

```sh
go test ./tests -run '^Test(SandboxRunnerLabelSelection|SandboxExecLabels|SandboxLabelSchemasAndCatalog)$' -count=1 -v
go test ./tests -run '^Test(SandboxExecLabelDispatchPostgres|SandboxExecGuardsAndDispatchAuthorization|SandboxRunnerGovernance|SandboxJobs|SandboxRunTokenAccess|WorkflowSandboxJailAcrossProcesses)$' -count=1 -v
```

在 `runner/` 运行 `go test ./... -count=1 -v`。在 `frontend/` 运行 `pnpm test:runners && pnpm test:workflow`。浏览器和实际助手验收使用两个独立节点凭据，分别启动无标签节点和声明 `--labels "cuda12.4.1,playwright"` 的对应环境节点。

1. 在 AI运行器列表核对声明。重启第二台并更新标签，核对节点 ID 不变，编辑器重新加载后候选也更新。复原标签。
2. 仅授予编辑者必要的工作流权限（含 node_catalog、script_execute），不授予运维权限。中英文分别检查脚本标签候选、手填和清空。选两个标签时命中 1 台，指定另一台名称后告警。保存并重开草稿，确认配置保留。手填缺失标签时允许保存，运行失败并列出缺失标签，作业表无对应记录。
3. 在租户运营助手中检查真实工具描述和确认后的作业归属。请求 cuda12.4.1 仅派到第二台，省略标签取最小 ID，大小写不匹配时报告 runner_unavailable。两台均离线后开启新一轮，工具应隐藏。核对重放同一 invocation 或 node_run 只产生一条作业，工作目录限制和输出脱敏不变。

## #364 沙箱运行面与触发者权限

在 `platform/` 运行以下命令。第一组使用内存注册表、签名令牌和 HTTP 测试服务，第二组使用隔离 PostgreSQL + pgvector（`AINP_TEST_DATABASE_DSN`），第三组按 #361 配置 Redis、Linux jail、runner 和 rootfs。跳过单列。

```sh
go test ./tests -count=1 -v -run '^Test(RunProjectionEligibility|RunActionDirectoryHTTP|SandboxRunGuide|SandboxRunHelp|RunTokenAudienceAndTTL|SandboxExecDeclarationAndConfirmationModes|SandboxExecLabels)$'
go test ./tests -count=1 -v -run '^Test(SandboxRunTokenAccess|SandboxWorkflowTriggerIdentity|SandboxRunMigrationRoundTrip|SandboxExecGuardsAndDispatchAuthorization|SandboxJobs|WorkflowPageHelpApplyStorage)$'
go test ./tests -count=1 -v -run '^Test(WorkflowSandboxJailAcrossProcesses|SandboxExecDetachedJailAcrossProcesses)$' -timeout 15m
```

- 在数据库夹具中对比手动触发者与管理员的不同账号和授权版本。无人值守用例从已写入所有者的 Run 开始，覆盖动作事件和定时来源的身份约定，不模拟调度器。核对领取目录身份、令牌绑定、签发与终态审计，以及清单内权限或脚本权限缺失时拒绝派发。
- 核对旧 `action_scope` 快照不会截断授权，未加载或未列入图清单的 `workflow.list` 仍可调用。撤权后目录收缩，越权调用与授权版本变化返回 403，过期租约或终态返回 401。跨帧回显使用测试凭据，只核对脱敏标志。分进程 Python 作业须先发现输入结构，再成功调用两项动作。
- 审查时另用独立 API、worker、真实模型与浏览器，在隔离租户运行运营助手。准备在线节点，授予 `operations.runner_list` 和只读测试权限。中英文各请求一次“在沙箱中用代码查询我能访问的工作流总数，只返回总数”。检查直接加载的工具描述仅有变量名、路径和目录摘要，按现有模式确认。授权用户应可通过 `navigation.help` 读取 `ai.runners` 配方。撤销菜单权限后不可读，所有节点离线后工具隐藏。
- 让普通账号手动运行管理员创建的脚本，再以所有者触发无人值守运行。按两人的权限差异核对目录和 403、工作目录与审计。只留请求 ID、状态和计数，核查模型请求、日志和审计无令牌值。最后执行 `go test ./... -count=1` 并单列环境跳过项。

## #367 沙箱脚本输入输出

从仓库根目录执行轻量检查。使用 Go 1.25.6、Python 3、Node 22 和 pnpm 10.5，前端先按锁文件安装依赖。

```sh
python3 -m unittest discover -s tests -p test_runner_install_scripts.py
(cd runner && go test ./tests -count=1 -run '^TestProvision$')
(cd platform && go test ./tests -count=1 -run '^Test(SandboxRunHelp|Workflow(Script.*|Template(Arguments|Compile|Branch|ScopeAndNull|MultilinePrompt)|ApplySandbox(Iteration|PreservesActions|Catalog)?|PageHelp(Recipe|EditExisting)|Catalog(AndMenus|Subschema)|CopilotDiscoveryContracts))$')
(cd frontend && pnpm typecheck && pnpm test:workflow)
```

审查环境按 #361 和 #364 配置隔离 PG、Redis、非特权 Linux 用户命名空间、runner 及安装器。使用同一提交构造的新 rootfs。未运行或跳过的检查单列。

```sh
(cd runner && AINP_TEST_BUILD_ROOTFS=1 go test ./tests -run '^TestBuiltRootfsInJail$' -count=1 -v)
(cd platform && go test ./tests -run '^TestWorkflowSandboxJailAcrossProcesses$' -count=1 -v)
```

- 在中英文编辑器分别以 `@` 插入运行输入和上游字段，混排字面量并设同名 mapping。按知识库条目建图，保存重开。检查类型、下游变量树与工作流 inspect 返回的直接路径。删除必填输出或改错类型后试跑应失败，不应向下游发布不合规结果。清除声明后复测直接打印文本和 JSON。
- 用有脚本权限的真实助手查 `navigation.help` 的 ai.workflows 和 script 目录，要求分别用 Python 与 Node 计算 12 + 4。核对显式导入、输入快照、结果 16 及审批流程。用带中文的近 8 KiB 输出检查字节边界，超限不依赖完整留存。执行平台和 runner 的 `go test ./... -count=1`，另记跳过、耗时及与基线的差异。

### #366 作业记录原文留存

在 `platform/` 使用 Go 1.25.6，集成用例配置独立 PostgreSQL + pgvector 的 `AINP_TEST_DATABASE_DSN`，并提供 `AINP_TEST_REDIS_ADDR`。分进程使用支持用户命名空间的 Linux、`AINP_TEST_SANDBOX_RUNNER_BIN_DIR` 和 `AINP_TEST_ROOTFS`。使用测试专用数据，验收证据仅记录长度、相等性及作业 ID。

```sh
go test ./tests -count=1 -v -run '^Test(SandboxJobRecordWire|SandboxJobs|SandboxJobRetentionMigrationRoundTrip|SandboxRunnerGovernance)$'
go test ./tests -count=1 -v -run '^TestWorkflowSandboxJailAcrossProcesses$' -timeout 15m
go test ./... -count=1
```

- `TestSandboxJobs` 验证 64 KiB 命令、跨帧环境值、混合换行、NUL、分流、1 MiB 边界与超限、失败终态、重复帧和载荷销毁。模拟旧数据时，两处事件各缺一部分，检查重组及旧版标记。用权限缺失、跨租户和具体授权账号核对响应。
- 工作流分进程用例核对 Python 与 JavaScript 源码、包裹命令、运行与版本引用、原始回显和实时流脱敏。另手动运行草稿、节点调试和含同名子节点的迭代，随后修改草稿，核对记录来自当时图快照。空库反复应用 0116、down、up，另在有原文的隔离副本验证 down 报错且三列仍在。
- `frontend/` 执行 `pnpm test:runners`、`pnpm typecheck`、`pnpm build`。浏览器打开 AI运行器 → 详情 → 任务记录 → 展开行，切换执行脚本、stdout、stderr 和源码/命令，确认只读、复制、换行、行号、高亮及长行和多行内部滚动。在 zh-CN/en-US、明暗主题、窄窗口、翻页、刷新及身份切换下复查。用满额输出的 20 条记录检查响应时间和内存，确认同一时间只挂载选中的查看器。

### #402 执行器详情

沿用 #366 的测试环境与真实 jail runner。无需 LLM，使用工作流脚本节点生成真实任务。只在隔离租户用无敏感内容的样例截图，原文对比只记录长度和相等性。

```sh
# platform/
go test ./tests -count=1 -v -run '^Test(RunnerDetailReusesListPermission|SandboxRunnerGovernance|SandboxJobs|WorkflowSandboxJailAcrossProcesses)$' -timeout 20m
# frontend/
pnpm test:runners && pnpm test:table-actions && pnpm test:visual-contract
pnpm typecheck && pnpm lint && pnpm build
```

1. 分进程启动 API、独立 ai-worker 和真实 runner。分别点名称和「详情」进入同一隐藏页面。手动运行、草稿调试生成超过 20 个任务，包含成功、失败和排队情况。让独立 worker 在节点断开后写入失败终态，再刷新核对统计和失败列表。确认无常驻请求。自动用例 `TestSandboxJobs/delete_guard_and_history/separate_worker_sweep` 在同进程补扫之前检查两接口。
2. 对照下方 SQL 和详情响应，确认配置、运行、六项统计和最近 10 条任务。任务记录按状态筛选、清空均回到第一页，切换页面后重复。中英文、明暗主题下分别截取两页签，核对相对时间悬停、工作流名称、退出码和摘要。对照接口 ID 集合断言可见文本中没有原始标识。用不含 ID 的样例避免误判原文。
3. 在两个页签展开任务。分别复制源码、原始命令、stdout、stderr，与 API 字段逐字对比，包括空白、长行、混合换行。检查 legacy 提示、无源码回退、助手会话跳转。任务详情的原文约定沿用 #366。
4. 分别验证无列表权限时直达失败，仅列表权限时没有任务请求，无下线或删除权限时对应操作隐藏。对比列表与页头的确认文案。取消时无请求，在线删除禁用，强制下线后刷新状态，删除成功返回列表，原有任务仍可经授权 API 查询。

```sql
-- psql 变量 tenant、runner 取自隔离测试夹具
SELECT count(*) AS total,
       100.0 * sum((status='completed')::int) / nullif(sum((status IN ('completed','failed'))::int),0) AS success_rate,
       count(*) FILTER (WHERE status='failed') AS failed,
       count(*) FILTER (WHERE status='running') AS running,
       count(*) FILTER (WHERE status='queued') AS queued,
       avg(extract(epoch FROM finished_at-started_at)*1000) FILTER (WHERE finished_at>=started_at) AS average_duration_ms,
       max(started_at) AS last_started_at
FROM sandbox_jobs WHERE tenant_id=:'tenant' AND runner_id=:'runner';
```
