# Memory Evaluation Suite v1（#292–#297）

审查固定同一提交、测试租户和模型版本再运行。结果分为脚本模型、真实端点、数据库、浏览器及分进程五类。每类分别记录通过、失败和未执行。杨明锋负责最终产品验收。

## 准备与命令

从仓库根目录进入 `platform/`。使用 Go 1.25.6、Python 3.10+、PostgreSQL 17+（public 下安装 pgvector）及隔离 Redis。按 [测试环境契约](README.md) 设置 `AINP_TEST_DATABASE_DSN`（键值格式，测试用户可建临时 schema）、`AINP_TEST_REDIS_ADDR`。PG 夹具只清理自己创建的随机 schema。不要指向业务实例。

按以下前缀分别注入 `BASE_URL`、`MODEL`、`API_KEY`。密钥只由测试 Secrets 提供，禁止复用编码代理配置。使用具体模型版本，若供应商只返回别名，报告中注明实际版本未知。开始前固定部署、模型 ID、维度和时区，不得根据结果切换。

| 前缀 | 用途 |
| --- | --- |
| `AINP_TEST_LLM_` | OpenAI Compatible，流式、工具和 response-only function，质量样本与 Dream |
| `AINP_TEST_LLM_RESPONSES_` | Anthropic Messages，保留历史变量名 |
| `AINP_TEST_LLM_OPENAI_RESPONSES_` | OpenAI Responses，单独的真实端点 |
| `AINP_TEST_EMBEDDING_` | OpenAI Compatible Embedding，支持 dimensions，核对实际维度、同义命中与关闭向量后的空结果 |

```bash
go mod verify && go build ./...
go test ./migrations -count=1
go test ./tests -run 'TestEino|TestAIModel|TestAIConversation|TestAIMemory|TestMemory' -count=1 -v -timeout 90m
python3 tests/memory_evaluation.py > /tmp/memory-scripted.jsonl
AINP_TEST_MEMORY_QUALITY=1 python3 tests/memory_evaluation.py --live > /tmp/memory-live.jsonl
go test ./... -count=1 -timeout 90m
```

第一条 Python 命令关闭真实供应商，只做自检。第二条开启已配置的真实端点，其中质量样本预计 202 次结构化请求，另有跨会话、三协议、向量和 Dream 请求。脚本第一行先写模型与文件哈希，第二行写各用例状态、12 组结论及受控指标。返回 1 表示失败，2 表示缺项，0 只表示清单内的 Go 用例完成。父用例通过不能抵消子用例跳过。失败复跑用 `go test ./tests -run '^TestMemoryEvaluationLive$' -count=1 -v -timeout 4h` 等原始命令并保留原环境及门控变量。只摘录样本编号、失败类别、计数和时长，不发布原始请求、日志、Prompt、向量、DSN 或授权信息。

## 固定判分

- `ai_memory_evaluation_test.go` 的 memoryCorpus 固定 10 个初值、纠正值与查询主题。逐项重复 10 次，每次为独立授权项目，插入 5 条无关事实，分别在新会话记住、查询、纠正、再查询。共 100 次保存、100 次纠正、200 个查询，各有 1 个相关项。另有 3 个交由模型判断且不应保存的负例（含凭据；#349 起移除推理前机械拦截，机密边界由提示词承担）。单线程，无预热。脚本与真实运行互不混算。模型温度 0，提取 Prompt 1.6.0、Schema 3、原生写入 1.1.0、Dream 2.7.0（1.5.0/2.6.0 基线作废：提取补用户亲述结果置信度指引与临时分句禁入 content，Dream 的 topic/stage 覆盖改为必须并单列强调，需重跑；2.5.0 基线作废：#349 记忆链路去机械化——提取允许归纳 content 与用户委托保存助手总结、机密纯提示词约束；Dream 计划约束迁入提示词、apply 宽容跳过坏操作、队列单批失败不堵队，需重跑）、引用 1.1.0、反馈边界 1.4.0（1.3.0 基线作废：save/update/forget 直参契约进提示词、遗忘移除命令正则解析，需重跑），以运行前的文件哈希锁定。模型输出不参与确定预期。
- #305 增加普通措辞样本（`ai_memory_autonomy_live_test.go` 的 TestMemoryAutonomyLive，Dream 侧由 TestMemoryDreamLive 覆盖）：用户说“这次分批导入顺利完成”“本次批量导入卡在超时”“先检查表头再按仓库分批导入，十个仓库都正常入库”，分别检查保存、失败教训、有效做法与来源引用；另用只有计划或推测的说法检查不产生已验证结果。检查 `summary` 与 `content` 均可为原文之外的忠实归纳，不再要求逐字对应，来源消息引用必须真实。TestMemoryDreamLive 不以单次模型调用作为唯一判定：偶发漏判在全新授权空间最多重试 3 次并记录漏判率，3 次仍缺少单列 failure（或其他必需 kind）判失败，不把“缺少 failure 也算通过”作为放宽条件。模型偶发不合 Schema 时按生产同款重试一次，仍失败计入失败。关闭记忆、临时会话、遗忘和跨租户/用户/项目隔离沿用下列控制用例，均须独立记录执行结果。
- #306 增加完整任务轨迹用例（`ai_memory_task_trace_test.go`）：TestMemoryTaskTracePostgres 核验含失败、重试、参数修正与最终状态的任务，其整理输入逐字包含全部调用与结果（含无关工具），不按类型或成败过滤，结论保留 run/调用/结果哈希引用，canonical 修订触发重处理、在途篡改回滚；TestMemoryTaskTraceControlsPostgres 核验临时会话、遗忘回执、遗忘水位、关闭开关、Agent 撤权与跨用户读取整条失效；TestMemoryTaskTraceOnlyPostgres 核验纯轨迹批次以 stage 概括，越界编号/非法 kind/缺事实的 duplicate/空计划按宽容 apply 单独跳过或接受、好操作保留；TestMemoryTaskTraceNoContentExclusionPostgres 核验凭据形状与 UUID 内容不再被机械排除、完整轨迹触达模型；超 256KiB 轨迹仍走骨架裁剪、裁剪后仍超限才整条排除；TestMemoryTaskTraceRecallPostgres 核验新会话按任务语义召回相关经验并附 trace_refs。真实模型轨迹归纳需在审查环境注入端点后，以含完整轨迹的夹具单独复跑，沿用 #305 漏判重试口径；TestMemoryDreamLive 覆盖事实归纳。
- #349 增加去机械化回归：TestMemoryDelegatedSavePostgres 核验"你自己记住"委托保存返回 saved=true，落 observing/derived 经验并带 assistant_inference 来源、user_delegated_summary 标注与 14 天有效期；TestMemoryReasoningTurnEligiblePostgres 核验含 reasoning_text 的终态回复正常提取不再 ineligible_delta；TestMemoryDreamLenientApplyPostgres 核验幻觉编号/非法 kind/缺来源操作单独跳过不拒单不 panic；TestMemoryDreamQueueFaultTolerancePostgres 核验队头坏批不堵后续批次、失败批游标不确认且下轮恢复；TestMemoryLegacySnapshotLoadsPostgres 核验含已删除字段的旧策略快照不再静默丢弃轨迹/事实。机密与高敏信息由提取/整理提示词约束，脚本负例模拟合规模型返回空候选。
- 保存成功数 / 100 ≥ 99%，纠正成功数 / 100 ≥ 98%。正例必须收到提交回执，匹配预期值、本人逐字来源和当前 Run 的有效 Evidence，只有一个对应 active 事实。纠正须指向上一次写入的 ID，旧行已 superseded 且有 valid_to。模型错误保留在分母并单独报错。
- 召回按 Top-5、2000 Token 预算下 `RenderMemoryView` 实际输出的去重引用判分。命中相关 ID 数 / 200 ≥ 95%，无关引用数 / 全部注入项 ≤ 5%。查询走数据库和自动参考路径，真实向量及原生主题选择另测。无依据或错误值的新增事实 / 全部新事实 ≤ 1%，计入未生效的新行，预置干扰项不入分母。后两项各至少 100 项。任一分母为零、样本不足、未完成或模式混用不得宣称达标。
- 普通写入治理审批和确认记录须为零。负例、删除重放、关停期读写、跨用户或跨租户泄露、记忆故障阻断主对话都要求零违规，报告每项执行次数和违规数。任何权限泄露单独判失败。业务高风险确认必须照常暂停、恢复、审计。
- `TestMemoryEvaluationLatencyPostgres` 固定 1000 条 active，最早一条低热度命中，4 并发，连接上限 16。先关闭闲置连接复用，再开启 16 个闲置连接，每阶段各 100 次，P95 取升序第 95 项，各须 ≤ 300 ms。计时含授权、并行 SQL、回表和证据校验，排除远端模型。此处冷暖指连接池，数据库共享缓存不清空。物理冷缓存须在独占新实例重启后另报首次请求，不得对共享数据库清缓存。
- 逐次记录模型时间、输入/输出/缓存 Token 和供应商报告的美元费用，未报告记未知。模型与即时写入 P95 分列。浏览器从发送到最终回复渲染的耗时单列，不能用 Provider 时间代替。独立进程测量对照 Invocation 与 Job 重试次数，失败请求也列明费用是否可得。

## 十二组与六单覆盖

| 组 | 工单 | 可复现证据与反例 |
| --- | --- | --- |
| 明确记忆 | #293 #297 | EvaluationPostgres / Live、本人管理 Action，核对回执、普通审批零次，凭据和网页指令零写入 |
| 隐式偏好 | #293 | ExtractionMigrationPostgres，同会话重复仍观察，独立会话促进生效，助手和伪造来源不可学习 |
| 跨会话 | #294 | LiveCrossSession、新指令覆盖偏好、预算去重、三协议 StreamsLive 与 EmbeddingLive |
| 时间历史 | #294 #296 | RelativeCalendar 与 HybridRecall，昨天、上月、夏令时边界、过期、历史开关和无关查询 |
| 纠正冲突 | #293 #297 | 100 次替代、重复证据、异键归并、同值异用途、歧义和迟到旧增量 |
| 项目隔离 | #292 #294 | 原生读写、项目撤权、另一个项目仍可用，按项目清空不越界 |
| 经验学习 | #295 #306 | DreamPostgres 与 DayProfile，验证导入经验、多会话来源、单次失败过期及修订失效；TaskTracePostgres 验证完整轨迹输入、来源追溯与跨会话语义召回 |
| Dream | #295 #306 #349 | 原生规划、真实主题与阶段、失败漏判有限重试与漏判率、空转零调用、超时、租约到期、重启和并发纠正；轨迹游标、纯轨迹 stage、宽容 apply 与队列容错、在途篡改回滚 |
| 遗忘防复活 | #296 #297 | ForgetCommittedUserCommand、全清、重放与 0111 回退，原聊天和无关账号保留 |
| 临时与关闭 | #293 #296 | HistoryControls、旧开关、四种组合、临时与预览、在途关开不补采 |
| 多租户权限 | #292 #294 #296 | NativeMemoryPostgres、七个 Slot、他人详情和 mutation 拒绝、权限热撤销 |
| 故障性能成本 | #292 #295 #297 | 召回和压缩故障、冷热连接、计量、多进程订阅、确认恢复、取消及终态 |

### 升级、回退及存量比对

在临时 schema 运行 `go test ./tests -run 'TestMemoryRetirementPostgres|TestMemoryExtractionMigrationPostgres|TestNativeMemoryPostgres|TestMemoryHybridRecall|TestMigrationRunner' -count=1 -v`。Retirement 用同一基线做两次升级及回退，含重复应用、历史决定、旧水位、批次和失效状态，第二轮仅擦除夹具指定条目并确认归档计划不复活。另在脱敏 #296 副本停写，执行 `go run ./cmd/ainp-migrate -config "$TEST_CONFIG" status`，仅待 0111 时执行同命令的 `up`，重启两次核对 Host。对副本在单个事务中按 [0111 回退说明](../../docs/development/ai-memory-runtime.md) 验证 down，再丢弃副本，禁止调整真实迁移账本。三阶段比较逐租户账号开关、各状态条数、ID/revision 集合、消息和事实摘要哈希、版本及 Evidence 数、删除水位与业务行数。仅输出差异计数。补建的 Evaluation 单列，其他未预期差异须停止升级。

### 分进程和浏览器

使用隔离配置 `TEST_CONFIG`，开启 Jobs 与 Outbox，关闭 embedded_worker。创建两个测试租户，各一名普通账号，第一租户再建一名管理员。将工作区默认 Agent 固定在启用记忆、具备七项绑定及测试模型 Alias 的版本。分终端从 `platform/` 启动以下命令。并发重投时再启动一个 AI Worker。

```bash
go run ./cmd/ainp -config "$TEST_CONFIG"
WORKER_QUEUES=ai=1 go run ./cmd/ainp-worker -config "$TEST_CONFIG"
WORKER_QUEUES=critical=6,default=3,file=2,notification=2 go run ./cmd/ainp-worker -config "$TEST_CONFIG"
```

按 [SSE 验收](../../docs/guides/eino-acceptance.md) 对三个协议逐一执行。记录 API、两类 Worker 的独立进程、Run → Step → Outbox → Job → Evaluation → Evidence → Recall 的匿名编号与版本。核对压缩、风险操作确认暂停/恢复、断线按序号续传、取消只有一次终态。分别在慢请求期间撤权、关闭后重开、遗忘并重投旧 Job，检查写回被拒绝。关闭向量服务验证词法召回，暂停后台 Worker 验证主对话完成，恢复后核对相同消息只提交一次。用另一账号及另一租户尝试读取或纠正原条目，均应拒绝。

前端在 `frontend/` 执行 `pnpm install --frozen-lockfile && pnpm typecheck && pnpm build && pnpm exec vitest run tests/ai/memory-workbench.test.ts`，站点以 history 模式挂在根路径并连接上述真实 API。用专属空白账号分别登录两个浏览器上下文，中文桌面和英文移动端各保存独立 Playwright storage state 到仓库外受限临时文件。设置 `AINP_TEST_UI_URL`、`AINP_TEST_UI_STATE_DESKTOP`、`AINP_TEST_UI_STATE_MOBILE`。安装 Python Playwright 和 Chromium 后执行 `python3 tests/ai/memory_e2e.py`。脚本会写入合成称呼、发起跨设备查询和临时会话，仅截取 Builder 策略标题和管理页控件至 `/tmp/ainp-memory-evidence`。运行后销毁认证文件，人工复核图片脱敏，再附 PR。未配置返回 2。每次重跑使用全新夹具，防止旧画像掩盖失败。

## 杨明锋最终产品手验

使用另一组空白隔离账号。每步留匿名 Run 编号、预期与实测、耗时、截图及失败复测记录。

1. **身份自动保存**　在普通工作区说“我叫小林，是青鸟项目的采购负责人”。后台完成后本人事实可见，没有记忆审批弹窗。
2. **新会话画像**　新开会话问“我负责什么”。回答引用采购背景，画像能追溯到第一步，其他账号不可见。
3. **隐式偏好**　在两个独立会话用表格看进度。第一次不应固化，后续可形成推断。明确要求纯文本时以本轮为准。
4. **项目延续**　通过授权创建入口绑定青鸟项目，在新会话延续项目决定。切到另一项目或撤销授权后不应带出项目事实。
5. **事实纠正**　明确说“职责从采购改为质检”。新会话只使用质检，原值处于已替代状态。
6. **历史决策**　记录昨天选择蓝色方案，按用户时区追问昨天决定。核对发生日期与依据，上月无此事件。
7. **管理中心**　从个人主页和 Workspace 打开相同工作台，搜索、看来源、纠正、单删、按项目清空。另一设备刷新结果一致，过期 revision 冲突。
8. **自然语言遗忘**　让助手忘掉唯一指定的质检职责。只有提交后才称已删除。模糊指令应澄清，重启、重放和重新登录后已删项仍不可召回。
9. **临时对话**　创建临时聊天，问已有偏好并提一个新称呼。不得加载画像或保存新称呼，普通会话仍保有未删事实。
10. **清空后新会话**　只对该验收账号确认全清。换设备、新开会话并重放旧任务，画像、检索、历史参考和 Dream 不恢复旧值，原聊天与业务记录可查。

最终结论由杨明锋填写。自动报告不代签。
