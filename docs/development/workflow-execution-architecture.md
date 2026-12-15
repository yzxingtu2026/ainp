# 工作流中断恢复与循环子图验证

2026-12-15，#203 的 A 阶段（#233），基于 `main@5d6395e8` 和 Eino v0.9.23。本文区分夹具实测与后续实现约定。线上行为仍见[工作流领域与节点目录](./workflow.md#调度检查点与恢复)。

**决策**　保留普通 DAG、RunOutputs 和 v1 串行迭代。#234 可以按本文的原子暂停、独立等待记录和代次校验方案实施。生产放行仍需通过 #234 的并发、授权、故障、迁移与回退验收。若无法同事务提交等待与检查点，或无法拒绝旧代次回写，应停止接入业务等待。此次没有变更生产表、调度方式、发布格式、依赖或运行配置。

## 实测与选型

[离线对照](../../platform/tests/workflow_execution_test.go)使用相同的整数输入 10、70，预期分别得到 `[11,12,13]`、`[71,72,73]`。Eino 专有 API 仅出现在 [fixture](../../platform/framework/einoadapter/fixture/workflow_modes.go) 中。父图均为 `AllPredecessor`，关闭 eager execution。

| 方案 | 状态与顺序 | 实际观察 | 采用范围 |
| --- | --- | --- | --- |
| [当前编译器](../../platform/framework/einoadapter/workflowgraph/compile.go) | 三个并行节点写不同键，汇合按 a、b、c 取值。跨节点引用由同一 Run 的成功事实回填 | 每个输入经过两次内部检查点后直接完成。无环拓扑约束执行，DAG 不依赖循环步数限制 | 普通主图、互斥分支、汇合和旧发布版本 |
| 带 local state 的 DAG | `WithGenLocalState` 每次调用创建三个槽。分支在 `ProcessState` 内写指定下标，汇合复制。锁仅保护临界区，完成次序没有保证 | 同一编译产物并发运行两组输入，各 50 次，未发生重复占槽、串值或乱序。这里只验证内存作用域 | 可用作单次计算的暂存区。持久化、授权、审计、预算仍在 AINP |
| 有界循环子图 | 仅内部 `AnyPredecessor`，单节点沿回边传递累积数组。外层仍为 DAG | 条件在第 3 轮退出。永真条件恰好执行 5 次后返回 `ErrExceedMaxSteps`，上限由 `WithMaxRunSteps(5)` 指定 | #239 有真实回跳需求时再评估。多节点的一轮可占多个 step，跨 Invoke 的轮次与预算另由平台累计 |
| 显式业务中断 | [单等待夹具](../../platform/framework/einoadapter/fixture/workflow_wait.go)按中断类型返回，检查点与等待元数据一起提交 | Worker 在决定前退出。新进程只推进选中分支和汇合，结果与普通图相同 | #234 先支持有独立等待事实的主图节点 |

### 为什么必须区分中断

现有 `Program.Run` 对所有可提取的中断立即再次 Invoke。这适用于 `WithInterruptAfterNodes` 的内部边界。业务节点可能再次请求输入，直接沿用该循环会反复尝试或因缺少决定失败。夹具在每次 Invoke 内暂存 `CheckPointStore.Set` 的字节。Eino 先调用 Set，随后才返回含中断目标的 `InterruptInfo`。等到两者齐备再执行短事务，期间无需持有数据库锁。

- 只有已知的普通节点后置边界可以自动继续。业务中断优先，检查 `RerunNodes`、根中断的类型、目标和载荷。未知或不完整的组合报错。夹具以节点数加一限制单次驱动的 Invoke 次数。
- 首次进入 gate 时用 `StatefulInterrupt` 保存确定性样例的上游输出，公开原因仅为 `account.review.v1`。恢复时用数据库中的目标调用一次 `ResumeWithData`，同时校验 `GetInterruptState` 和 `GetResumeContext`。缺少决定、错误目标、上游事实不一致均拒绝，下游调用为零。
- **已复现的限制**　此配置未启用 Eino 的图取消信号。v0.9.23 的 `compose/graph_run.go` 在没有持久化重跑输入时由 `restoreTasks` 构造零值。恢复时 gate 的直接输入为空，保存的中断状态和定向数据仍在。只读 `in["accounts"]` 做一致性检查会失败。复现见 `TestWorkflowExecutionApproval` 和 `approvalGate` 对空输入的断言。B 应保存必要的稳定引用和摘要，重读成功 NodeRun 校验，避免把整份业务数据放入中断载荷。

### 跨进程与故障注入

[PostgreSQL 夹具](../../platform/tests/workflow_execution_postgres_test.go)用随机 schema 下的 runs 和 facts 表模拟单租户。测试主进程承担决定服务，子进程各自建立连接，按 Run 和固定版本从数据库读取图。每次启动只传 schema 和任务坐标。业务等待由夹具图模拟，生产编译器执行同一拓扑的无中断对照。原有 Asynq Worker 链另行回归。此实验没有部署新的 HTTP 接口或生产唤醒任务。

```text
start → accounts → gate ── true  → detail  ──┐
                       └─ false → decline ──┴→ merge → end
```

merge 按 detail、decline 顺序调用 `EvaluateAggregate`。end 通过 `RunOutputs` 跨节点读取 accounts.total。决定服务在首个 Worker 退出后读取等待，连续提交相反的决定，条件更新分别影响 1、0 行。新 Worker 从第 1 代恢复，仅进入一个动作、一次 merge、一次 end。成功事实按 Run 和节点唯一插入，重复执行会报错。原 Run 最终有五条事实，gate 的决定单独保存在 runs 中。

下列为同一次执行的脱敏日志摘录，省略 Go 测试前缀、重复字段及内部目标标识。退出码 23 是指定位置的 `os.Exit(23)`，由父进程断言。

```text
decision server pid=40002 PostgreSQL=16.15 fsync=on
worker pid=40017 run=pause phase=pause exit=0
generation=0 waiting=true restored=0 visited=[start accounts] writes=5 checkpoint_bytes=2754
server recovered pause reason=account.review.v1 bytes=2754 facts=2
worker pid=40033 run=pause phase=resume exit=0
generation=1 waiting=false restored=2 visited=[detail merge end] writes=6 checkpoint_bytes=2567
decision rows=1,0 result={"choice":"detail","count":7} control=equal facts=5

worker pid=40050 run=before-checkpoint phase=before-checkpoint exit=23
worker pid=40067 run=before-checkpoint phase=retry exit=0
generation=0 waiting=true restored=2 visited=[accounts] writes=2 checkpoint_bytes=2754
worker pid=40083 run=before-checkpoint phase=resume exit=0
decision rows=1,0 result={"choice":"detail","count":7} control=equal facts=5

worker pid=40102 run=after-checkpoint phase=after-checkpoint exit=23
server recovered pause reason=account.review.v1 bytes=2754 facts=2
worker pid=40118 run=after-checkpoint phase=resume exit=0
generation=1 waiting=false restored=2 visited=[decline merge end] writes=6 checkpoint_bytes=2568
decision rows=1,0 result={"choice":"decline","count":7} control=equal facts=5
```

| 故障点或反例 | 实测 | 后续处置 |
| --- | --- | --- |
| accounts 成功提交，下一次 Set 前退出 | 上一检查点指向 accounts。重试进入执行器，直接返回已有结果，两次写入均为检查点，没有再次插入事实 | 用稳定的节点实例键查成功记录，再推进检查点。未提交的外部调用另行核对 |
| 暂停检查点提交后、发通知或唤醒前退出 | 服务仍能查到目标、原因和 2754 字节检查点，拒绝决定命中 decline | 等待和引用必须一次发布。通知丢失可重查，决定与 Outbox 也必须同事务提交 |
| 在中断状态放入 `chan int` | `unknown type: chan int`，Set 次数为零 | 限定可序列化的数据类型及大小。失败不发布半条等待，保留上一检查点 |
| 破坏检查点字节，或把待执行的 gate 改名 | 分别返回 `load checkpoint from store fail` 和 `channel[node:gate] from checkpoint is not registered`，两者节点访问数均为零 | 拒绝恢复，保留证据。引擎发现不了所有同名语义变化，平台必须先校验版本 |
| 原编译器写出的无包装 v1 检查点 | 同版本重新编译后只访问 gate、detail、merge、end。跨进程的迭代样例也能读回 v1 字节 | 保留原存储键、编译器、节点键和序列化路径，不假定跨 Eino 版本兼容 |

## 给 E 的迭代基线

[基线代码](../../platform/tests/workflow_execution_baseline_test.go)复用 [iteration.json](../../platform/tests/testdata/workflow/iteration.json)、`workflowgraph.Compile` 和 [CompileIteration](../../platform/framework/einoadapter/workflowgraph/iteration.go)。输入按顺序取 id 1 到 N，上限设为 1000。索引 `0…4N/5−1` 已提交，下一项查询前返回 `IterationInterruption`，进程退出。新进程不给执行器原始列表，仅从旧检查点取上游。每项以 Run、父实例、下标和节点查一条记录，未命中才执行确定性 detail 并插入。断言顺序、完整输出、执行数、成功数及实际调用次数。

每档三个独立 Run，每个 Run 使用两个独立 Worker。表内耗时为 `Program.Run` 墙钟微秒，不含进程启动、建连、读图或编译。读写按夹具实际执行的 SELECT、INSERT、UPDATE 语句计数，包含检查点和子项事实，排除建表、验收查询和 PostgreSQL 内部 I/O。检查点列按本阶段最后保留的字节数和本阶段累计写入字节数列出。动作列仅统计 detail，其他节点是控制或输入替身。

| 项数 | 阶段 | 三次原始耗时（μs） | 中位数（μs） | 每次读 / 写 | 检查点保留 / 累写（B） | 实调 / 复用 |
| ---: | --- | --- | ---: | ---: | ---: | ---: |
| 10 | 中断前 | 24808、33617、34044 | 33617 | 11 / 10 | 1880 / 3761 | 8 / 0 |
| 10 | 恢复 | 16037、25944、24279 | 24279 | 12 / 3 | 1787 / 1787 | 2 / 8 |
| 100 | 中断前 | 127587、148745、123139 | 127587 | 83 / 82 | 2961 / 5923 | 80 / 0 |
| 100 | 恢复 | 52663、57823、50813 | 52663 | 102 / 21 | 2058 / 2058 | 20 / 80 |
| 1000 | 中断前 | 1132178、1039374、1011798 | 1039374 | 803 / 802 | 14662 / 29325 | 800 / 0 |
| 1000 | 恢复 | 338190、299624、301050 | 301050 | 1002 / 201 | 5659 / 5659 | 200 / 800 |

**观察**　恢复从 0 重建聚合。1000 项时进入 1000 次子项查找，另有两次检查点读取，实际仅调用剩余 200 次。**推断**　持久化游标或批量读取前缀可能降低查询成本。三次样本无法确定生产尾延迟，夹具省略生产鉴权、锁、审计和网络动作。#238 应在相同故障点对照游标和局部子图，另计进度写放大、存储与首跑成本。缺少业务时延目标时保留现状。

## B 的执行契约（提案）

[当前 Job](../../platform/modules/workflow/studio/job.go) 以 Run ID 去重，只允许同 Job 更高 attempt 接管，仅在 attempt 大于 1 时回填输出。[节点提交](../../platform/modules/workflow/studio/node.go)和[检查点写入](../../platform/modules/workflow/studio/run.go)也依赖 attempt。跨等待的新 Job 可以从 attempt 1 开始。为此必须分离恢复代次、Job 重试次数和节点业务幂等键。

### 状态与事务边界

下图每个 T 代表独立的短数据库事务。业务动作和 Eino Invoke 均在事务外。g 为当前 Run 的调度代次，首次为 0。

```text
T0 固定版本、主体、输入、Run queued(g) + Outbox
     ↓ 投递 job(run,g)
T1 认领 running(g,job,attempt) → 调用节点 → T2 NodeRun succeeded + output
     ↑                                         ↓
     └──── 同一 Worker 继续 ← T3 内部检查点 ────┤
                                                ├─ 完成 → T6 Run succeeded / failed + 事件
                                                ↓ 业务中断
T4 检查点引用 + 等待集合 + NodeRun waiting + Run paused(g) + 事件
     ↓ 提交成功后释放 Worker、租约和计时器，结束本次 Job
     ├─ 部分决定 → T5 保存决定，仍为 paused(g)
     ├─ 全部就绪 → T5 决定 + queued(g+1) + Outbox → T1 新 Job，attempt=1
     └─ 取消或不可路由的超时 → T6 关闭未决等待、节点与 Run + 事件
```

- T1 从可信 JobRun 和 Run 恢复租户与身份，重验当前权限、执行策略、版本和可用性。新代首次认领绑定 Job ID，代内仅同一 Job 的更高 attempt 能接管。所有节点准入、结果、检查点、暂停、终态及取消监视均检查租户、Run、状态、generation、job_id、attempt。失配即停止，不能把旧结果投到新一代。T3 后的继续沿用当前认领，不重复执行 T1。
- T2 成功后才能向 RunOutputs 记账。每次恢复均按同租户、同 Run 的成功主图 NodeRun 回填，排除子项与未完成行。保留直接前驱优先、跳过为 null、候选有序首个非 null 的语义。动作幂等键绑定逻辑节点实例和业务尝试，跨 Worker、Job 与恢复代次保持稳定。外部已写、本地成功事实尚未提交时先按业务键核对或使用目标幂等接口，结果不明且不可核对则停止并转人工，检查点无法提供外部恰好一次保证。
- T3/T4 使用每次 Invoke 私有缓冲。Set 返回后若进程在 T4 前退出，数据库仍有上一条有效边界，按 T2 事实重试。T4 同时写入不可变检查点及其引用、每个根等待和可查询状态，失败整体回滚。提交后丢失应答时，同代 Job 看到 paused 就结束。不能先覆盖唯一检查点再单独补等候元数据。
- T5 以相同顺序锁 Run 和等待实例，使用租户事务及 dblock。校验未决状态、期限、处理者授权、结果 Schema、版本和代次。决定、审计关联、节点结果及最后一项带来的代次更新和 Outbox 原子提交。出错回滚，重复请求只返回已授权的既有结果或冲突。旧代消息和旧 Worker 均无权提交。Outbox 以 `run_id + generation` 去重并重试，投递后未确认可重复投递。按持久化未决截止时间及待投递事实补偿，不依赖通知或进程内定时器。
- T6 同样与 T5 串行裁决。到期以数据库时间判定，超时有显式出口时作为独立决定，永不隐式同意。取消或已终态后拒绝唤醒。paused 计入活跃 Run，阻止软删除。禁用、版本失效、权限撤销或无法恢复主体时停止推进，关闭待办并记录可审计原因。等待期间不占用 Job 尝试，业务总期限继续计时。

### 标识、输入与接口

| 所有者 | 建议契约 | 约束 |
| --- | --- | --- |
| B · 引擎适配 | `Advance(run, claim, checkpoint_ref, decisions) → Completed(outputs) / Paused(waits, checkpoint_ref) / error` | 内部边界不对外暴露。引用绑定 tenant、run、固定 version 或快照摘要、引擎及编解码版本、检查点序号与内容摘要。目标 ID 只在服务端映射 |
| B · 等待服务 | `Pause(claim, checkpoint, waits[])`、`Resolve(wait_id, generation, outcome, request_key)`、`Expire(wait_id, generation)`、`Cancel(run_id)` | 使用独立不透明 wait_id，唯一约束覆盖租户、Run、节点实例、等待代次和逻辑序号。实例含容器路径、父实例和下标。记录类型、期限、状态、原因、来源、授权对象、结果版本、审计引用和原检查点 |
| B · 调度 | `Enqueue(run_id, generation)`、`Claim(run_id, generation, job_id, attempt)` | 消息只携带定位信息。Worker 从已提交结果构造目标到类型化数据的映射。客户端不能提交租户、执行身份、目标地址、任意字节或直接指定状态 |
| C · #235 | `human_confirmation.v1`，指定处理人、最小摘要和到期时间。结果为同意、拒绝或超时及受限意见 | 决定服务取得真实处理者和时间，处理人不替换 Run 执行主体。取消独立结算。草稿与单节点调试首版提前拒绝真实派单 |
| F · #236 | `agent_completion.v1`，按父 Run、节点实例、逻辑次序建立唯一子 Run 关联，固定 Agent 版本、输入摘要和预算 | 启动幂等，子任务早完成时回查终态，工具确认期间继续等待。仅以匹配的终态及通过 Schema 的结果结算。传播取消、核算成本并处理迟到事件 |
| D · #237 | 同一 Resolve 接口接收受信事件关联或到期事实 | 验证来源、归属、期限和唯一匹配，恢复原 Run，与启动新 Run 的触发器分开 |

**并发等待**　一个检查点可以对应多个独立 wait_id。建议采用同一批次全部就绪后整体恢复的方式。按节点实例稳定排序写入全部根中断，部分决定只更新本行，最后一项在 Run 锁内产生一次新代次和一次调度。Worker 以 `BatchResumeWithData` 定向传入全部目标，保留已经完成的同层分支。禁止用最后一个决定覆盖其余等待。夹具只验证单等待，遇到未知组合会拒绝。B 在多等待及混合边界测试通过前须在发布阶段拒绝可能同时等待的拓扑，运行时发现未覆盖的组合也要明确失败并保留上一检查点。

### 兼容、回退和待验证事项

1. 增量迁移沿用旧列，已有 Run 归入第 0 代，保留旧 Job ID、attempt 和幂等键。先部署可识别新旧格式的读端，再允许创建新等待。既有发布版本走原 DAG，草稿用创建时的 graph_snapshot，单节点调试继续用原模拟上游。老 Worker 不能认领新格式任务。
2. 恢复前核验固定图和编解码版本、引用归属、摘要和完整性。只有真正的首次运行可以把未找到检查点当作新执行。已有恢复引用丢失、类型未知或格式不兼容时保留事实并明确报错，由对应旧版本 Worker 接手或转人工。禁止清空检查点、强制从头执行或替换为最新发布图。
3. 回退先停新等待入口，保留能处理新代次的 Worker、到期扫描与 Outbox，盘点 paused、已决定未消费、新格式在途任务及待投递事件。全部排空或经授权取消并核对副作用后才能降级。存在活跃引用时阻止删列、删表及旧二进制接管。
4. #234 仍须实测多等待批次、旧 Worker 迟到、决定与取消或超时竞态、跨租户与撤权、Outbox 前后退出、外部写成功后退出及旧库回退。还需根据实际载荷定检查点大小和保留期。C 需确定待办可见字段、意见上限及失效处理，F 需确定子任务预算与等待时长口径。这些均未在 A 中实现。

## 复跑与环境

实测环境为 Linux x86_64 临时容器、Go 1.25.6、Eino v0.9.23、PostgreSQL 16.15（回环连接，`fsync=on`）。既有独立 Asynq Worker 回归使用 Redis 7.0.15。测试仅用确定性替身。以下命令从仓库根目录开始，数据库按[测试环境契约](../../platform/tests/README.md)注入。未设置 DSN 的数据库用例会 SKIP，不计通过。

```sh
cd platform
go test -race ./tests -run '^Test(WorkflowExecution(Modes|CheckpointErrors|LegacyCheckpoint|Approval)|EinoImportsStayInsideAdapter|BackendTestsStayInCentralTestPackage)$' -count=3 -v
go test ./tests -run '^TestWorkflowExecutionPostgres$' -count=1 -v
go test ./tests -run '^TestWorkflow(WorkerRecoveryAndPolicies|UpstreamAccountWorker|IterationAccountWorker|AggregateWorker)$' -count=1 -timeout 8m -v
```

第二条测试命令仅需隔离 PostgreSQL 和建临时 schema 权限。子进程的 `WORKFLOW_EXECUTION_JOB` 由测试自动设置，无需配置。第三条还需 `AINP_TEST_REDIS_ADDR`，四项均通过，覆盖现有 Worker 被杀后的恢复、上游穿透、聚合及迭代。没有新增生产环境变量。可在装有 postgresql-common 的临时容器中用以下命令单独复现第二条，登录信息由 pg_virtualenv 传给子进程，环境随命令退出清理。

```sh
pg_virtualenv -t -o fsync=on sh -c '
  export AINP_TEST_DATABASE_DSN="host=$PGHOST port=$PGPORT user=$PGUSER dbname=$PGDATABASE sslmode=disable"
  go test ./tests -run "^TestWorkflowExecutionPostgres$" -count=1 -v
'
```
