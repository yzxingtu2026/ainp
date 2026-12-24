# 租户运行器的节点治理

租户管理员从 AI → AI运行器签发凭据，每个节点使用独立凭据。页面先创建待领取记录，再由创建者领取一次明文。此后平台仅保存 SHA-256 摘要和掩码前缀。若领取时断网且明文已发出，请吊销原凭据并生成新密钥。

## 运行器标签路由

`sandbox.exec` 和工作流 `script` 配置都接受可选的 `labels` 字符串数组，最多 32 项，每项 1 至 64 个字符。按 runs-on 的 AND 语义精确匹配，区分大小写。省略或传 `[]` 时不限标签。脚本的 `runner_name` 继续按名称精确匹配，与标签条件同时生效。平台用 `sandboxrunner.SelectRunner` 选取当前租户符合条件且 ID 最小的在线节点，不按容量分配。

例如，工具参数 `{"command":"python3 --version","labels":["cuda12.4.1","playwright"]}` 要求同一台节点同时具备两个标签。模型描述只显示在线标签的去重并集，分别出现在两台机器上的标签不能组合派发。无在线节点时隐藏工具。工作流编辑器通过 `workflow.node_catalog` 获取 `runners` 数组，每项仅含 `name` 和 `labels`，无需运维列表权限。目录是打开编辑器时的快照，可以手填尚未上线的标签并保存。派发前会重新查询，找不到匹配节点时报告请求条件，工具返回 `runner_unavailable`，脚本节点失败，均不入队、不自动重试。

官方节点可用 `ainp-sandbox-runner --labels "cuda12.4.1,playwright"` 启动，安装器可用 `--start --labels "cuda12.4.1,playwright"`。按逗号拆分，去除每项首尾空白，按首次出现顺序去重后计数。空项、无效 UTF-8 或超限会在注册前报错。用相同凭据重新启动会替换声明，省略参数可清空标签。

第三方执行器在 v2 Declare 中直接传 `"labels":["windows-latest","playwright"]`。建议用约定的小写环境名，区分滚动系统名称（`windows-latest`）、固定版本（`cuda12.4.1`）和已安装工具（`playwright`）。声明应对应实际环境，不要填写凭据、地址或私有标识。标签仅用于路由，不提供安全隔离、授权、软件安装或命令适配。工作流脚本仍使用 POSIX 命令。租户、身份、工作目录、作业归属及重放绑定校验保持不变。

### 升级与回退

沿用既有节点标签列、协议 v2 和工作流图 v1，无数据库迁移。先升级 API 与 worker，再启用编辑器和启动参数。回退前暂停依赖标签的调用与触发器，等待在途作业结束。将含 `labels` 的脚本恢复到兼容版本或删去该字段后重新发布，核对剩余名称约束能否选中合适环境。旧平台无法保证按标签选派，不能安全省略条件的流程保持停用。回退 runner 时移除 `--labels`，用原凭据重启。

## 节点协议 v2

客户端与 Host 共用 `platform/framework/sandboxrunner`。在部署的 HTTPS API 基地址上发起 POST，请求头携带 `Authorization: Bearer <节点凭据>`。租户身份来自凭据哈希查出的有效租户。可选 `tenant_id` 用于核对绑定。服务端使用平台收包时间记录心跳。

| 路径 | 请求字段 | 成功响应的 data |
| --- | --- | --- |
| `/api/v1/sandbox-runners/declare` | `protocol_version`、`name`、`capacity`，可选字符串数组 `labels` | `runner_id`、`protocol_version` |
| `/api/v1/sandbox-runners/heartbeat` | `protocol_version`、注册返回的 `runner_id` | 同上 |

同一凭据重试注册会刷新原节点。协议版本不符、凭据无效、凭据吊销、租户不符、节点不可用分别通过信封的 `message_key` 返回 `runner.version_mismatch`、`runner.invalid_token`、`runner.revoked_token`、`runner.tenant_mismatch`、`runner.node_unavailable`。API 实例按直连来源地址限流至每分钟 600 次，HTTP 429 后应延迟重试。

## 在线状态与审计

`config.yaml` 中的 `sandbox_runner.heartbeat_ttl` 默认 `90s`，API 与 ai-worker 应使用相同设置。建议节点每 30 秒心跳一次。列表与 `App.RunnerDirectory.OnlineRunners(ctx, tenantID)` 在读取时核对期限，后者还核对调用方已认证租户。消费 `ai` 队列的独立 worker 在启动时以及每隔 `min(TTL, lease_ttl/3, 1s)` 将过期行标为离线。普通心跳超时可由下次心跳恢复。强制下线的节点须换新凭据注册。吊销凭据与关联节点下线在同一事务提交。

首次成功注册与审计记录同事务写入。签发、领取、强制下线、吊销经 Action 执行链审计，记录资源 ID。平台运维助手使用现有 `system.operations` Contract 按调用者权限发现治理工具。签发工具经确认后返回待领取记录 ID，明文领取仅通过后台会话，独立于工具输出和幂等缓存。

| 权限组 | Action |
| --- | --- |
| 沙箱节点运维 | `operations.runner_list`（含详情）、`operations.runner_job_list`、`operations.runner_force_offline`、`operations.runner_delete` |
| 沙箱节点配置 | `operations.runner_token_list`、`operations.runner_token_create`、`operations.runner_token_revoke` |

管理端请求前缀为 `/api/v1/operations/runners/`。创建调用 `tokens/create`（名称、必需的 Idempotency-Key），领取调用 `tokens/issue`（记录 ID、同一创建者和创建权限）。复制的启动脚本使用节点 PATH 中已安装的 `ainp-sandbox-runner` 和 `flock`，通过进程环境提供 API 地址与凭据。同一账号重复启动时保留已有进程。节点二进制与安装包由 #114 提供。

## 验证

后端在 `platform/` 下运行 `go test -v ./tests -run '^TestSandboxRunnerGovernance$'`。设置 `AINP_TEST_DATABASE_DSN` 以使用临时 PostgreSQL schema，同时设置 `AINP_TEST_REDIS_ADDR` 以启动独立 ai-worker 子进程。测试客户端经真实 HTTP 发起声明、心跳和治理请求，并从数据库验证周期下线。前端在 `frontend/` 下运行 `pnpm test:runners` 和 `pnpm test:menu`。

## 作业派发与结果通道（#118）

`App.SandboxJobs` 是 ai-worker 内部接口。`Create` 接收 runner/run/invocation、命令、可选工作目录及超时；`GetJob`、`Wait`、`CancelJob` 查询或终止作业。它不注册为管理 Action。派发校验当前 authenticated tenant/principal 与 Run/Invocation 归属；授权归工具运行时：Invocation 处于 running，或存在已批准/已消耗的确认（ask 批准执行时 Run 仍在 waiting_confirmation），或存在引用该 Invocation 的已启动后台任务（detached 会提前完成 Invocation）。Run 须处于非终态（queued/running/waiting_confirmation/paused）。确认与权限模式由既有工具运行时负责。相同 `(tenant_id, invocation_id)` 只产生一条作业，worker 恢复后再次提交返回原记录，任何终态均不重新入队。更换命令不代表可以重用 Invocation。

API 和 ai-worker 共用 PostgreSQL；API 负责节点协议，ai-worker 周期处理超时、断线和向既有 Run 事件通道转发输出。事件使用 `(job_id, job_sequence)` 去重，持久化转发游标；worker 在事件已写入但游标未提交时崩溃，恢复后也不会重复写 Run 事件。迁移 `0088_sandbox_jobs.sql` 新增两张租户表及 tenant/runner/run/invocation 复合约束，生产升级使用版本迁移，开发自动建表使用同一 SQL。

| config.yaml 键 | 默认 | 约束及含义 |
| --- | --- | --- |
| `sandbox_runner.poll_timeout` | `20s` | 长轮询等待上限，配置最大 `1m` |
| `sandbox_runner.job_timeout` | `10m` | 排队加执行总超时上限，配置最大 `1h`；每个作业可缩短 |
| `sandbox_runner.lease_ttl` | `30s` | claim 后租约，至少 `1s`；输出或空数据帧延长，但不越过总 deadline |
| `sandbox_runner.exec_default_timeout` | `60s` | exec 工具未传 `timeout_seconds` 时的默认执行超时 |
| `sandbox_runner.exec_max_timeout` | `10m` | exec 工具 `timeout_seconds` 上限，超过拒绝派发 |

作业命令、运行令牌和显式授予的租户 env 的临时载荷使用已有 Credential Cipher 及包含 tenant/job/field 的 AAD 加密持久化，终态清除密文载荷。所有节点端点复用 runner Bearer 鉴权、协议版本和 tenant 绑定；节点编号还须属于当前凭据，节点必须在线且未吊销。claim 通过事务序列化并检查节点容量，失效租约不可重新领取。

| POST 路径（前缀 `/api/v1/sandbox-runners`） | 请求与返回 |
| --- | --- |
| `/jobs/poll` | Handshake + runner_id；只返回 `job_ids`，没有命令/env |
| `/jobs/claim` | 上述字段 + job_id；原子领取并返回 tenant_id/user_id/command/env/lease_id/lease_expires_at/deadline，以及可选的 workdir |
| `/jobs/stream` | NDJSON Chunk 帧（也支持单帧 JSON）；每帧包含 Handshake、runner_id、job_id、lease_id、sequence、stream、data；响应为最后确认的 sequence 与 lease_expires_at |
| `/jobs/terminal` | Lease 字段 + 下一 sequence + exit_code；零为 completed，非零为 failed；相同终态帧重发幂等 |

作业的 `workdir` 与命令一同写入加密载荷。空值或省略字段（包括升级前的载荷）表示租户内该用户的工作目录根。非空时使用 UTF-8 相对路径和 `/` 分隔符，最长 512 字节。派发时拒绝绝对路径、盘符前缀、反斜杠、NUL 和任何完整的 `..` 路径段。

claim 中的 `tenant_id` 来自作业行，`user_id` 来自派发时验证过的 Run，与 workdir 一同加密持久化。内部 Submit 可传 user_id 核对身份。升级前缺少 user_id 的排队作业无法安全确定用户目录，claim 会拒绝领取，作业按原 deadline 超时。

runner（#114）须从 claim 返回的身份确定 `<root>/<tenant>/<user>`，在该根下解析工作目录。应在打开目录时核实实际解析结果仍位于该根内，包含符号链接和并发替换的情形。无法确认身份、目录或归属时须拒绝执行。

`sequence` 从 1 开始，在 stdout/stderr 之间共用且连续递增。回传失败时应停止发送并核对错误，不能重跑命令；新批次从上一批确认序号继续。单帧 data 最大 32KiB、单请求最大 4MiB/4096 帧、作业输出总计最大 1MiB，stdout/stderr 摘要各保留前 8KiB。可发送空 data 维持租约；节点须在本地 deadline、lease 或服务端拒绝时停止执行。HTTP 断开允许在原 lease 内恢复传输，lease 过期或节点离线后 failed，永不自动执行重试。服务端不能保证已断线远程进程已结束，中文终态明确提示执行结果不确定。

stdout/stderr 持久化为顺序事件并由 worker 转发 `run.sandbox_output`、`run.sandbox_terminal`，不是另建回放页面。env 值在输出中精确脱敏；跨分片可能命中 secret 的尾部仅以密文暂存，在后续分片或终态处理。管理作业记录单独保存命令和输出原文。env map 只随加密领取载荷下发，终态销毁。job 终态审计仅记录状态和资源标识。变形/编码后的 secret 无法靠精确匹配识别，runner 本地隔离与输出策略仍由节点负责。

### 运行令牌与作业归属

**令牌代表触发者。** Agent 使用发起用户，工作流使用持久化的 `WorkflowRun.TriggeredBy` 和 `AuthVersion`。手动运行取点击运行的用户，定时、动作事件等无人值守来源应将所有者写为触发者。管理员拥有的工作流由普通用户手动运行时，作业工作目录和运行 API 均按普通用户身份解析。即使管理员可以调用某个动作，普通用户缺少该权限时脚本也会收到 403。签发、调用、失效审计以 Run 为主体，`on_behalf_of` 记录触发者。

- `owner_type=agent` 保留 Run、ToolInvocation、ToolScope 和 Conversation 绑定。工具的确认策略不变，加载了哪些 Action 不影响作业 API。
- `owner_type=workflow` 使用租户、WorkflowRun、NodeRun 复合外键，以租户和 NodeRun 去重。正式运行复核发布版本、所有者账号及其授权版本，调试运行沿用固定的调试图。节点须列入 `sandbox.nodes`，触发者须持有 `workflow.script_execute` 且可使用 `sandbox.actions` 的每一项。此清单是派发前提，不能授予权限或限制运行 API。原生动作节点的双主体和单动作约束保持不变。
- 工作流输出与终态由 worker 按作业游标写入 `workflow.sandbox_event.v1` Outbox，聚合 ID 为 WorkflowRun ID。事件写入和游标推进共用事务。迁移 0095 将存量行归为 agent。仅在撤销 0095 本身时使用 `platform/migrations/down/0095_run_sandbox.sql`，恢复旧约束前需归档并清理 workflow 作业及关联事件，仍有此类行时回滚会中止。

#### 作业进程如何调用 API

`AINP_API_BASE_URL` 由后端公开基址 `mcp.base_url` 加 `/api/run/v1/` 构成。令牌仅经 claim 加密载荷解密后注入作业进程的 `AINP_TOKEN`。请求使用 `Authorization: Bearer <作业令牌>`，仅发送到注入的基址。内部工作流根令牌只供派发使用。管理端会话、节点凭据和根令牌均不能访问作业 API。

| 相对基址的请求 | 契约 |
| --- | --- |
| `GET actions?page=1&page_size=20` | 先过滤权限，按 ID 升序分页。返回 `data.items/total/page/page_size`，从第 1 页开始，默认 20 项，最多 100 项。每项含 `id/title/description/input_schema/permission_code/risk/side_effect`。仅需认证时权限码为空。标题和描述支持 `Accept-Language`。 |
| `POST actions/<id>` | 按所选项的 `input_schema` 发送 JSON 对象。仍由注册的 Action 执行校验、鉴权、幂等和审计。检查信封的 `code/message_key/data`，仅 `code=0` 表示成功。 |

`action.ProjectRunActions` 从当前租户触发者权限投影运行面，读写全量：写入、变更、高风险与需确认动作只要触发者有权即纳入，不看逐动作的 RunSafe、主体/访问面声明或确认标记（#371 owner 拍板，令牌即委托授权）。唯一技术性排除是 `InteractiveOnly`（须真人在环，沙箱不可行）；租户域、附加权限与权限码逐项核对。**业务身份归属**：run 令牌在执行边界把业务主体还原为触发者账户——附件、知识库、记忆等用户归属资源一律落在触发者名下，与会话互通互用；平台审计仍记 run actor + OnBehalfOf 触发者。`sandbox_jobs.action_scope` 仅保存派发时的审计快照。每次 GET 和 POST 都会复核当前权限和 AuthVersion，目录结果不能用作后续授权。撤权后对应动作从目录消失，越权调用或触发者授权版本变化返回 403。写/破坏性动作可被模型生成代码经临时令牌调用且无逐次确认，爆炸半径 = 触发者本人权限 + 作业寿命；租户管理员可按需收紧用户角色权限作为上层约束。

作业 JWT 绑定租户、触发者、授权版本、Run、调用或节点和作业 ID，到期时间取 deadline 加 15 秒与签发后一小时的较早值。请求还要求作业处于 running、未到 deadline、租约有效且关联运行活跃。**作业结束即失效**，15 秒不提供额外执行时间。缺少有效凭据、租约失效或作业终态返回 401。终态清除加密载荷，旧版缺少授权标记的载荷按空环境执行。运行时提示词、实时事件、日志与审计禁止附带令牌值。实时 stdout/stderr 对原值跨帧脱敏。作业记录会完整留存命令中包含或输出中回显的值。

运行器在线时，`sandbox.exec` 的动态描述给出环境变量名、调用约定、当前可调数量和最多 1024 字节的 ID 与标题预览。完整输入结构只由作业运行时查询。有菜单权限时通过 `navigation.help` 读取 `menu_id=ai.runners` 的中英文 curl 示例、分页和错误处理。

#### #364 升级与回退

沿用迁移 0095 的列和现有作业协议，无新增数据库迁移或历史数据重写。升级和回退前暂停新派发并排空在途作业，在同一维护窗口切换 API 和 worker，避免混用新旧身份及快照语义。升级前核对脚本所需的触发者权限、用户目录和数据可见范围。回退时停用依赖目录或清单外动作的脚本，恢复兼容版本，确认旧版工作流按所有者权限执行符合预期后再恢复派发。无需回退数据库或 runner。

#371 将运行面从只读投影放开为读写全量（仅租户 + 触发者实时权限为边界）。升级后触发者有权的写入、变更与需确认动作即可被脚本调用且无逐次确认；上线前按需收紧相关用户角色权限。回退到 #371 之前版本时，依赖写动作的脚本会重新收到 403，须先停用或改回只读编排。

### 租户环境变量授权

可选设置 `ai.sandbox_env` 通过统一 Settings Provider 读取。secret 字段 `variables` 保存变量名到值的 JSON，`grants` 字段保存租户管理员为每个工作流或单次 Agent Run 授予的变量名列表。例如 `{"workflow:<workflow_id>":["REPORT_KEY"],"agent:<run_id>":["API_TOKEN"]}`。缺少 Definition 或授权列表时，仅提供平台运行变量。变量集合最多 64 项、单个值最多 8 KiB、变量 JSON 最大 64 KiB。平台保留 `AINP_TOKEN` 与 `AINP_API_BASE_URL`。工作流 HTTP 凭据仍只由绑定目标源的 HTTP 执行器解析。

### 执行器详情与任务记录（#402）

从「AI运行器」的名称或「详情」进入隐藏路由 `/ai/runners/:id`。路由和只读 Action `operations.runner_get` 复用 `operations.runner_list`。向 `POST /api/v1/operations/runners/get` 提交 `{"id":"<执行器 UUID>"}`，得到与列表同口径的节点、`current_protocol_version`、`credential`（仅前缀与吊销时间）和 `stats`。节点被强制下线与凭据被吊销分别展示。节点不存在、已删除或属于其他租户时均返回资源不存在。

`stats` 按认证租户和执行器聚合全部历史，任务表的状态筛选不影响统计。

| 字段 | 口径 |
| --- | --- |
| `total` | 含取消、排队和进行中的全部任务 |
| `success_rate` | 百分数，100 × completed / (completed + failed)，无结果时为 null |
| `failed` | failed 数量 |
| `running`、`queued` | 分别计数，在同一卡片展示 |
| `average_duration_ms` | 起止时间有效的任务取结束减开始的平均毫秒数，无样本时为 null |
| `last_started_at` | 最近一次实际开始时间，未开始过为 null |

在详情页还需具备 `operations.runner_job_list` 权限才能查看最近十条任务和分页记录。接口 `jobs/list` 接受可选 `status`，按 `operations.sandbox_job_status` 过滤后计数和分页，按创建时间倒序、ID 升序排列。工作流运行按租户关联当前工作流名称，助手任务或工作流已不可用时 `workflow_name` 为空。原始记录 ID 仅用于取数、关联和会话跳转，界面不渲染这些字段。会话继续执行 owner/visibility 鉴权。列表和详情共用强制下线与删除确认逻辑，详见 [删除与历史留存](issue-401-runner-deletion.md)。

详情页手动刷新，无后台轮询。此次沿用 0116、0117 及既有索引，不新增数据库迁移、环境变量或 runner 协议。前端和 API 应在同一发布窗口配套更新或回退，避免旧前端不识别新菜单组件。回退时恢复上一版前端和 API，保留历史任务与迁移账本，无需回退数据库、worker 或 runner。

### 作业原文留存与 0116 迁移

`POST /api/v1/operations/runners/jobs/list` 在同一租户的 `operations.runner_job_list` 权限下返回管理视图 `JobRecord`。其中 `command_full` 是进入派发的命令，`stdout_full`、`stderr_full` 按已确认帧逐字节保留，包括空白、换行、内嵌凭据、跨帧环境值和 NUL。命令上限 64 KiB，两路输出共用 1 MiB。超限帧整帧拒绝，已接收输出仍可查。**拥有此权限的账号可以读取原文中的秘密，应将权限限于受信运维人员。** `Receipt` 在运行时继续只提供脱敏摘要，实时流和摘要用转义文本表示 PostgreSQL text/jsonb 无法编码的 NUL。作业记录原文直接从 bytea 生成 JSON 字符串。

Agent 作业以 `agent_command` 展示 shell 命令，追溯调用、运行和 Agent 版本。工作流作业以 `workflow_source` 展示运行固定图中的脚本，优先读取 `graph_snapshot`，普通发布运行使用固定 `version_id`。迭代内按父容器和子节点定位，Node.js 映射为 JavaScript 高亮。可切换至包含映射输入和 shell 转义的完整命令。前端通用 `components/common/code-viewer.vue` 接收 `value`、`label` 和可选 `language`，只读 Monaco 支持行号、暗色主题、换行和组件内滚动。复制取原始 `value`，保留混合换行。

升级前暂停派发并排空在途作业，按部署流程备份后执行 `ainp-migrate status`、`ainp-migrate up`，同步更新 API、worker 和前端。生产与开发自动建表共用 `0116_sandbox_job_retention.sql`。新增三列允许 NULL，空字节串表示已留存且无输出。历史缺失输出按租户、作业和序号合并 `sandbox_job_events` 与 Agent Run 的 `run.sandbox_output`，去重后分流拼接，`output_legacy=true` 提示可能脱敏。历史终态已销毁的命令以 `command_available=false` 标注，仍可查看固定图源码。缺失源码时 `source_available=false`。

回退先停派发、排空并停写，备份数据库。回退应用可保留新增列，按目标版本的迁移历史校验要求使用升级前完整备份恢复。仅在隔离副本或受控维护窗口执行 `platform/migrations/down/0116_sandbox_job_retention.sql`，有原文的作业会阻止删列。若必须删除，先安全导出、核对三列及作业标识，经数据负责人确认后清空留存列再执行 down。生产账本由迁移工具维护，禁止手工修改。

在 `platform/` 下执行 `go test ./tests -run 'TestSandboxJobs|TestSandboxRunner|TestTenantDataAccessArchitecture' -v -count=1`，必须提供 `AINP_TEST_DATABASE_DSN` 和 `AINP_TEST_REDIS_ADDR`。`TestSandboxJobs/separate_worker_dispatch_env_events` 真实启动独立 ai-worker 子进程，在该进程创建作业，API 进程承载 HTTP claim/stream/terminal，验证加密设置下发、跨分片脱敏、Run 事件与终态审计去重。其他用例覆盖跨租户、并发 claim、租约与超时、断线不重试。缺少夹具时测试跳过，不算完成集成验收。

前端执行 `pnpm test:runners`（Vitest + Node 两套 runner）、`pnpm typecheck`、`pnpm build`。审查验收步骤见 [平台测试说明](../../platform/tests/README.md#402-执行器详情)。

## exec 内置工具（#113、#127）

`builtin:sandbox_exec`（`platform/modules/ai/experience/sandboxexec`）是编译期注册的 RuntimeSlot，列入 `system.operations` Contract 的 RequiredToolSelectors。**在线才可见**是投影期自然结果：`Project` 按 `RunnerDirectory.OnlineRunners` 过滤，目录查询失败按不可见处理；Registry 每轮搜索/加载/投影前刷新，slot 定义静态存在，上下线不做 register/unregister，`ai.tool_catalog_rebuild` 幂等且容忍工具消失。无在线 runner 时执行返回稳定中文引导（`runner_unavailable`），不产生悬空作业。exec 不进 MCP 工具目录（MCP 仅投影 SourceAction）。

输入契约：`command`（必填，≤65536 字节）、`labels`（可选，见[运行器标签路由](#运行器标签路由)）、`timeout_seconds`（可选，缺省 `exec_default_timeout`，超过 `exec_max_timeout` 拒绝）、`workdir`（可选相对路径，规则同作业派发）。元数据 Risk=medium、SideEffect=external、RequiresConfirmation=true，#110 三档语义原样适用：ask 弹确认、auto/full 免逐次确认，不给 shell 特判。

执行链路：确认后的 `Execute` 经 `App.SandboxJobs.Create` 派发（按标签筛选后取 ID 最小的在线节点），交付方式由可选布尔参数 `async` 决定。

| 调用方式 | 对话与结果交付 |
| --- | --- |
| 省略 `async` 或设为 `false` | 适合当前回答依赖命令输出时使用。源 Run 暂停并释放 worker，输出在本轮流式可见，作业结束后同轮续起。 |
| `async: true` | 适合长命令。调用先返回 `task_id`，对话可继续。作业结束后平台发出中文通知并自动唤醒新一轮，按原 `call_id` 交付终态结果。源轮仍活跃时沿用后台任务的延后投递机制。 |

两种模式共用确认、派发、运行器容量与超时配置。任务执行器 `Wait` 作业终态，把完整有界结果（stdout/stderr/exit_code，经 `aitool.SanitizeData` 与结果预算）写入任务行 `result_json`（迁移 `0089_background_task_result.sql`），唤醒路径优先用该结果而非 255 字节任务摘要，模型在续起轮拿到配对的工具输出。两种模式的输出和终态仍写入源 Run 的 `run.sandbox_output` 和 `run.sandbox_terminal` 事件。异步唤醒把有界的 stdout、stderr 和可用的退出码作为非指令数据交给模型。超时由作业 deadline 先行收尾（任务 deadline 留 60s 余量），执行器兜底取消；断线/超时 fail-closed 中文摘要回模型，副作用不幂等、永不自动重试。租户 env 值若被命令回显属已明示风险（注入为租户管理员 opt-in），不做内容级拦截。

验证：`go test ./tests -run 'TestSandboxExec' -v -count=1`（需 `AINP_TEST_DATABASE_DSN`）。覆盖动态可见性与搜索、目录重建幂等、无 runner 中文引导、输入校验、ValidateJob 三选一授权、ask 批准→派发→流式→唤醒全链路（真实 Run/确认/后台任务/独立 runner HTTP）、auto 免确认、超时 fail-closed 不重试、MCP 排除。分进程派发与脱敏回归见 `TestSandboxJobs`。异步分进程验收用 `TestSandboxExecDetachedJailAcrossProcesses`，在支持 jail 的 Linux 主机上提供 `AINP_TEST_DATABASE_DSN`、`AINP_TEST_REDIS_ADDR`、`AINP_TEST_ROOTFS` 和 `AINP_TEST_SANDBOX_RUNNER_BIN_DIR`。用例通过独立 AI 队列 worker 与 jail runner 核对模型收到的输出，并在测试日志记录任务及源轮、唤醒轮 ID。真实模型实测须真实登录环境（dev token 驱动不了 agent run 的既知前置）。

## 安装 Linux 节点

协议 v2 的节点容量为 1。成功领取作业后，节点准备所属用户的工作目录，再交给执行后端。默认后端为 `jail`：在每作业独立的 Linux 命名空间内真实执行命令并流式回传输出与退出码（见下「jail 执行后端」）。`-backend stub` 为非执行后端，用独立输出帧发送固定文本 `[AINP sandbox stub] no command executed` 和换行、退出码 0，不启动任何本地进程，供无特权 CI 与回滚使用。

1. 使用节点专用 Linux 服务账户。为它准备独占的 `/var/lib/ainp-sandbox`，属主为该账户，权限为 `0700`。也可用 `AINP_SANDBOX_STATE_DIR` 指定该账户拥有的绝对路径。该目录及其父路径由管理员控制。
2. 安装来源二选一。其一：从已校验 SHA256 并按 manifest 解包的同版本发布目录安装，平台项目声明 `runner_dir` 后包内提供 `bin/ainp-sandbox-runner` 和 `bin/install-sandbox-runner.sh`。其二（一键）：直接拉 GitHub Release 的安装器并运行，无需手填校验和——
   `curl -fsSL https://github.com/yzxingtu2026/ainp/releases/latest/download/install-sandbox-runner.sh | sh -s -- --start`。
   安装器按 `uname -m` 自动选 amd64/arm64，从同址 `.sha256` 自动下载校验和并校验后原子安装；`--bin-url`/`--bin-sha256` 可覆盖来源或钉死校验和。远程构造脚本也从同一 Release 下载并用 `.sha256` 校验，显式 `--bin-url` 时从其目录派生构造脚本地址。Release 以独立 asset 发布安装器、构造脚本及其 `.sha256`、双架构二进制及各自 `.sha256`。
3. 准备下表中的节点环境后启动。本地包来源运行 `sh bin/install-sandbox-runner.sh --start`；一键来源已在上一条启动。host url 与 token 优先环境变量（免交互），缺失时交互引导（token 不回显）。rootfs **默认自动构造**：安装器运行 `build-sandbox-rootfs.sh` 从 apt 镜像源拉取 deb、从 node 镜像拉取 tarball 并解包出本地工具链树（无需宿主已装工具、无需手填地址），节点经 `AINP_SANDBOX_ROOTFS_DIR` 直接使用；镜像可用 `AINP_ROOTFS_APT_MIRROR`/`AINP_ROOTFS_NODE_MIRROR`/`AINP_ROOTFS_NPM_REGISTRY` 换源。集中式固定版本部署可改设 `AINP_SANDBOX_ROOTFS_URL`+`AINP_SANDBOX_ROOTFS_SHA256`（成对提供）由节点下载校验。配置与凭据落 `0400` 私有文件（`node.env` 与 `runner-token`）供后续复用——重复安装/启动不再询问、不重复构造。脚本将二进制原子安装到 `$HOME/.local/bin` 并前台启动。重复安装复用相同文件，已运行进程持有状态目录锁。也可以省略 `--start` 只安装，之后用管理页复制的命令或进程管理器启动（管理页脚本会复用 `node.env` 的 rootfs 配置）。管理页脚本自带节点 token，请使用环境变量凭据模式，并把安装目录加入 PATH。`--start` 之后的参数原样传给节点，例如 `sh bin/install-sandbox-runner.sh --start -backend stub` 或附加限额 flag。

| 变量 | 设置 |
| --- | --- |
| `AINP_SANDBOX_API_BASE` | 平台 HTTPS 基地址，协议客户端在此地址后追加表中的完整路径。本机夹具可用回环 IP 的 HTTP 地址。 |
| `AINP_SANDBOX_RUNNER_TOKEN_FILE` 或 `AINP_SANDBOX_RUNNER_TOKEN` | 二选一。推荐通过凭据挂载提供私有普通文件（如 0400），内容为管理页领取的节点 token。 |
| `AINP_SANDBOX_ROOTFS_DIR` | 本地 rootfs 目录绝对路径（默认由安装器自动构造于 `$STATE_DIR/rootfs`）。显式设置优先于已保存的 URL；安装器检查必需工具入口，节点拒绝状态目录及其祖先目录，防止将宿主目录挂进 jail。 |
| `AINP_SANDBOX_ROOTFS_URL` | 可选集中式覆盖：版本固定的 tar.gz 对象 HTTPS 地址（须与 SHA256 成对提供）。可使用同地域内网 endpoint；私有对象支持预签名查询参数，节点拒绝重定向。 |
| `AINP_SANDBOX_ROOTFS_SHA256` | 集中式覆盖时该压缩对象的完整小写 SHA256，由发布工具链的一方通过可信渠道提供。 |
| `AINP_SANDBOX_STATE_DIR`、`AINP_SANDBOX_BIN_DIR` | 分别覆盖节点数据根和安装脚本的二进制目标目录。 |

### 准备与验证 rootfs

工具链维护者须将固定版本的 python3、pip、node、npm、pnpm、git、curl 及其所需库打包，并保留各工具版本与压缩包摘要的对应记录。包根使用 `bin/<工具名>`；七个入口均须为带执行位的普通文件。另需 `lib/ainp/ainp_io.py` 和 `lib/ainp/ainp_io.js` 两个可读非空普通文件。独立发布的 `build-sandbox-rootfs.sh` 自带两份模块，jail 内通过 `PYTHONPATH` 和 `NODE_PATH` 加载只读的 `/usr/lib/ainp`。用法见[沙箱脚本节点](workflow.md#沙箱脚本节点)。归档可包含目录和普通文件。制作便携包时须展开链接。压缩包最大 1 GiB，展开最大 4 GiB。二进制发布包和工具链对象单独分发。

`jail` 后端额外要求 `bin/sh` 为带执行位的普通文件（静态或自包含 shell），作为作业命令的解释器；缺失时节点启动即 fail-closed 中文引导。jail 把整个 rootfs 只读绑定为 `/usr`，并建立 `bin→usr/bin`、`lib→usr/lib`、`lib64→usr/lib64` 等 merged-usr 链接，因此工具链须按 FHS 布局携带各工具及其共享库（含 ELF 解释器），脚本 shebang 建议指向 `/usr/bin/env` 或 `/bin/sh`。`stub` 后端不执行命令，无此要求。

**从旧工具链升级**。旧目录缺少模块时，新安装器和节点会拒绝使用。不要覆盖在用目录。先用配套版本 `sh bin/build-sandbox-rootfs.sh "$HOME/ainp-rootfs-367"` 在全新路径构造，排空作业并停止节点，保留旧二进制、配置与目录。重新安装时显式传 `AINP_SANDBOX_ROOTFS_DIR="$HOME/ainp-rootfs-367"`，或为新归档同时配置不可变 URL 和 SHA256。核对已保存的 node.env 指向新版本后重启。回退先恢复兼容旧契约的图，再停节点、还原旧二进制及配置和对应工具树。

首启先下载、校验压缩字节，再在私有临时目录解包、核对入口，最后同文件系统原子安装到 `rootfs/<SHA256>`。只有成功后才注册节点。热启动复用完整版本目录，可离线复用；首次下载失败、摘要不符或缺少工具时会给出中文提示。排查对象地址、内网路由、签名有效期及摘要后重启。若本地缓存损坏，停节点并将该摘要对应的目录移出缓存，再从同一已核实对象安装。

### 工作目录、限额与停机

节点从 claim 的 `tenant_id`、`user_id` 定位 `workspaces/<tenant_id>/<user_id>/`，保留 `skills/`。相对 workdir 逐段打开并拒绝符号链接、上级路径及非私有目录。宿主目录统一归属节点服务账户的有效 UID，按已验证的租户与用户分目录；jail 内经用户命名空间把该 UID 映射为容器内 root，仅绑定当前用户目录为 `/work`。作业 env 只进入内存中的 `exec.Request.Env`，经 execve 精确注入 jail 进程；日志和本地状态均不记录命令、env 或请求体。

`-disk-bytes` 默认 1 GiB，准备目录时检查每用户已有占用。默认永久保留工作目录；可显式设置 `-retention 720h` 在启动时清理闲置超过 30 天的用户目录。最近使用时间在每次准备成功时刷新。进程预算默认 `-cpu-seconds 60 -memory-bytes 536870912 -pids 64`，由执行契约携带：stub 只写固定输出，jail 保留进程限额，内存预算仅在配置委派 cgroup 时强制执行。`-heartbeat` 默认 30s，须短于平台 TTL。

收到 SIGTERM 时，节点停止领取，已发出的 claim、输出和终态可在租约期限内收尾。临时网络错误按指数退避；响应丢失时，在同一租约上重发原序号。若断线直至租约耗尽，ai-worker 会将作业写为失败终态。运维回滚时先 drain，替换与目标平台配套的发布包，再注册。v1 与 v2 握手会返回 `runner.version_mismatch`，出现升级提示时核对两端版本。

## jail 执行后端

`jail`（`runner/internal/jail`，Linux amd64/arm64）是默认执行后端，以非 root 服务账户运行，无 docker daemon、无 socket。节点启动时先探测非特权用户命名空间可用性并核对 rootfs 的 `bin/sh`，任一不满足即 fail-closed 中文引导，不降级执行。

**每作业隔离**：节点 re-exec 自身进入子进程，`clone` 建立 user/mount/pid/ipc/uts 命名空间（共享宿主网络，见下），把服务账户 UID/GID 映射为容器内 root。子进程在私有挂载命名空间内以 tmpfs 为新根，只读绑定不可变 rootfs 为 `/usr`、读写绑定当前用户目录为 `/work`，另挂 `/tmp`、`/dev`（仅 null/zero/full/random/urandom/tty 与 shm）、全新 `/proc`，`pivot_root` 后 `MNT_DETACH` 分离宿主文件系统。jail 内进程看不到宿主目录或其他租户目录，`/proc` 仅含本作业进程。命令经 `execve("/bin/sh", ["sh","-c",command], env)` 执行，租户 env 由匿名管道传入后精确注入，不经 shell 插值、不落盘、不进日志、不出现在 argv 或子进程初始环境。

**网络边界（产品决策）**：jail 共享宿主网络命名空间，egress 开放，pip/pnpm 等可联网。这是租户管理员自有节点上的明示产品决策，而非隔离疏漏；需要强网络隔离的部署应走独立沙箱主机。

**资源限额**。jail 保留 `RLIMIT_CPU`（CPU 秒）、`RLIMIT_FSIZE`（单文件大小）、`RLIMIT_NPROC`（按服务 UID 在宿主计数并留节点余量）和 `RLIMIT_CORE=0`。超时由节点按作业 deadline 杀死 jail init，内核随即清理 PID 命名空间内的其他进程。

**内存预算**。`-memory-bytes` 默认 512 MiB。jail 不再按此值设置 `RLIMIT_AS`，以免限制 Node.js/V8 启动时预留的虚拟地址空间。服务账户自身继承的地址空间限制仍会生效，部署时检查 `/proc/<runner-pid>/limits` 的 `Max address space` 和 systemd 的 `LimitAS`。

- 配置 `-cgroup-root` 后，节点在委派的 cgroup v2 子树中为每个作业创建独立目录。先写入 `memory.max`、`pids.max`、`cpu.max`（单核速率，CPU 总量仍受 `RLIMIT_CPU` 约束），再移入 jail init 并放行命令。达到内存硬限额且无法回收时可能触发 OOM kill。委派配置错误时拒绝执行，不静默降级。
- 未配置时，内存预算仅为软约束。runner 不强制逐作业内存上限，作业可能耗尽宿主可用内存。需要硬限额的节点应先完成下方委派，并监控宿主内存压力。

**作业失败**。子进程提前退出、崩溃或等待异常仅使该作业失败。节点继续心跳和领取，命令不自动重试。stdout 和 stderr 共享有序帧序号。仍持有有效租约时，节点上报实际退出码，信号终止按 `128 + 信号编号` 编码，无法取得进程退出状态时使用 1。API 将非零结果记为 `failed`，在作业摘要与终态事件中保留退出码。协议 v2 无独立信号字段，显式退出码也可能相同，例如 133 提示可能为信号 5（SIGTRAP）。可在有权限的作业记录中核查 stderr。租约失效、作业取消或平台已判输出超限时停止发送，遵循平台终态。rootfs 校验失败、无法创建命名空间或凭据吊销等节点故障仍会停机。

**seccomp**：安装 `NO_NEW_PRIVS` 与 BPF 过滤器，拒绝 mount/umount/pivot_root/chroot、unshare/setns、新挂载 API、ptrace/process_vm_*、bpf/perf_event_open/userfaultfd/io_uring、kexec/模块加载、mknod、keyctl、时钟/主机名设置等危险 syscall（返回 EPERM），架构不符直接 kill；其余放行以保证工具链可用。命名空间已限定可达范围。

**监护与回滚**：jail init 在 execve 前 fork 一个仅用裸 syscall 的监护进程，监视节点管道；节点进程死亡（管道 EOF）即杀死 jail init，避免孤儿作业。运维回滚把 backend 切回 stub（`-backend stub`）即停用真实执行，fail-closed，不影响 runner 其余功能。

**隔离边界（务必明示）**：jail 共享宿主内核，隔离弱于真容器/微虚机；内核漏洞可被利用逃逸。强隔离长线走独立沙箱主机、gVisor 或 docker/Kata 等 VM 级 runtime，不在本后端范围。

**Ubuntu 24.04 AppArmor 前置**：24.04 默认 `kernel.apparmor_restrict_unprivileged_userns=1`，会给创建非特权 userns 的进程套 `unprivileged_userns` profile，剥掉 CAP_SYS_ADMIN（禁挂载）并拦截 `/proc/self/exe` re-exec，jail 因此 fail-closed 起不来（kern.log 见 `capability=21 sys_admin` 与 `exec /proc/self/exe` DENIED）。22.04 目标机无此限制。24.04 上常驻 jail 节点二选一：为 runner 二进制配允许 userns 的 AppArmor profile（生产推荐），或经管理员评估后设 `kernel.apparmor_restrict_unprivileged_userns=0`（放宽全局防护，共享机慎用）。验收可临时置 0、验毕恢复 1。

### 委派 cgroup v2 SOP（可选，启用精确限额）

非 root 节点写 cgroup 需管理员预先委派一棵子树。以 systemd 为例，为节点服务账户的 unit 设 `Delegate=yes`（或手工 chown 一棵子树），确保父级 `cgroup.subtree_control` 启用 `pids memory cpu`，且委派目录遵循 no-internal-process（节点进程置于其子 cgroup）。然后把该目录绝对路径传给 `-cgroup-root`。节点会在委派目录幂等启用子级控制器并为每作业建/删 cgroup。不具备委派条件时须明确接受上述内存软约束。

### #373 升级和回退

1. 协议仍为 v2，无数据库迁移。先升级平台 API 以记录新的失败摘要，历史记录不回填。旧 API 可接收退出码，但不会生成新摘要。
2. 在 company-dev 等测试节点核对当前 rootfs 路径与已部署版本、摘要和必需入口。本次未修改工具树，校验一致即可复用。在匹配架构的 Linux 上进入 `runner/`，执行 `CGO_ENABLED=0 go build -trimpath -o /tmp/ainp-sandbox-runner.new ./cmd/ainp-sandbox-runner`，记录提交和二进制 SHA256。
3. 维护窗口内暂停派发，发送 SIGTERM 并等进程排空退出。备份旧二进制和启动配置，在安装目录同一文件系统暂存并校验新文件，再原子替换。保持原凭据、工作目录、rootfs、标签和预算重启。核对节点注册、默认限额下 Node.js 与 Python 脚本成功、崩溃作业的退出码和随后心跳、下一作业的成功记录，再恢复派发。
4. 回退时再次排空并还原原二进制和启动配置，必要时独立回退 API。旧节点会重新受地址空间上限影响，回退前暂停依赖 Node.js 的派发，直至恢复可用版本。保留工作目录和作业记录。

### 验收

在 `runner/` 执行 `go test ./... -count=1 -v`。纯单元测试可另以 `go test -race ./tests -run '^Test(Node.*|OwnerAndStub|DrainReconnect|VersionMismatch|Provision|RunnerLabels)$'` 运行，覆盖并发输出序号、失败后心跳与后续领取、凭据吊销、缓存复用、目录隔离、丢响应重连和排空。

在允许非特权用户命名空间的原生 Linux amd64/arm64 主机上设置 `AINP_TEST_ROOTFS` 指向已验证的工具树、`AINP_TEST_SANDBOX_CGROUP_ROOT` 指向专用委派子树，运行 `go test ./tests -run '^TestJail' -count=1 -v`。分别核对默认预算下 Node.js/Python、未委派时地址空间继承、崩溃及输出复制失败、心跳与下一作业、CPU/文件大小限制、cgroup 内存 OOM 与进程数限制，以及既有命名空间和 seccomp 用例。跳过项需另行实测。Rosetta 的 mmap/seccomp 行为与原生 Linux 有差异。

默认镜像源构造链路在具备 apt/dpkg、镜像访问及非特权 user namespace 的原生 Linux 主机上执行 `AINP_TEST_BUILD_ROOTFS=1 go test ./tests -run '^TestBuiltRootfsInJail$' -count=1 -v`，验证 builder 产物通过 `CheckRootfs` 后可在 jail 内运行 python/node/git 与域名 HTTPS 请求。构造器仅接受不存在或空的绝对目标目录，拒绝系统目录；本地 `AINP_SANDBOX_ROOTFS_DIR` 与下载包遵循同一组必需工具入口校验。

在 `platform/` 设置 `AINP_TEST_DATABASE_DSN`（PostgreSQL + pgvector）、`AINP_TEST_REDIS_ADDR` 以及 `AINP_TEST_SANDBOX_RUNNER_BIN_DIR`（解包后的 bin 绝对路径），执行：

```sh
go test ./tests -run '^TestSandboxJobs$/^separate_worker_dispatch_env_events$' -count=1 -v
```

最后一个变量启用发布安装器及真实 runner 子进程（该全链路用例显式 `-backend stub`，验证协议与落盘边界，不执行真实命令）。临时 HTTP 对象服务提供带摘要的测试归档；API 与独立 ai-worker 使用真实 PostgreSQL、Redis。断言覆盖在线投影、固定输出、退出码、Run 输出与终态事件、私有工作目录和 env 落盘边界。每日和发布构建复用 native-build 执行此验收。真实命令执行（jail 内 python/node/pip/pnpm）的端到端验收在公司测试服务器以真实 rootfs 工具链留证。
