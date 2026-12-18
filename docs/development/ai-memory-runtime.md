# AI 长期记忆事实与投影协议

## 边界

`ai_memory_items` 是租户用户长期记忆的追加式事实源；全文、向量、按日摘要和当前画像均为可删除、可重建的投影。默认作用域为 `tenant_id + user_id`，可用 `agent_id` 进一步隔离。对话与消息继续保存来源正文，记忆只保存受控摘要、引用和内容哈希，禁止复制完整对话、工具结果或第三方原文。

时间语义必须分开：`occurred_at/occurred_end_at` 表示发生时间，`occurred_timezone/local_date/date_precision` 表示用户语义日期，`observed_at` 表示系统获知时间，`recorded_at` 表示正式记录时间，`valid_from/valid_to` 表示事实有效区间。不得用 `created_at` 替代任一业务时间。

## 生命周期与来源（#293）

工作记忆只在 Run 和 Step 中使用，会话记忆来自 canonical Message。两者都不写长期事实。情景事件归入 `episodic`，事实和偏好归入 `semantic`，用户个人步骤归入 `procedural`。个人经验不提升为组织规范或权限。项目只来自创建会话时已授权的 `memory_project_id`，写入与召回均复查 `ai_memory_project_grants`，不可从模型输出决定。Agent 专属或项目事实不进入全局画像。

- `active` 只在有效期内召回。低敏、用户明确表达且置信度至少 0.85 的陈述可直接生效。低于 0.65 的结果舍弃，其他未达门槛的内容进入最长 14 天的 `observing`，只用于比较证据。两次置信度均至少 0.8、来自不同会话的相同观察才可形成推断，保留 `inferred`。不产生待办、确认或拒绝任务。
- 同一用户、Agent 和项目范围内按类型、记忆类别和稳定键值合并，缺少属性时比较规范化正文。键名漂移时，逐字片段相同且值一致或互为包含，或同值且短片段是长片段中的完整分句，视为同一事实。仅值相同不归并。重复输入只追加证据，同一消息不能重复强化。匹配在账号锁内进行，遗忘和纠正的来源截止时间对换键重复也生效。
- 较新的高置信明确纠正优先使用原键。换键时，仅在原文含明确的新旧值替换片段（如“从表格改为看板”）且旧值唯一指向一个事实时回用旧键。多个无关属性共享旧值时放弃本次歧义纠正。纠正追加 Item、Version、Evidence，结束原事实及等价异键副本的有效期，逐项写入 supersedes 关系和变更事件。弱冲突不得覆盖当前事实。
- `revoked / deleted / expired / superseded` 同步退出召回。单项撤销记录 `forgotten_at` 并撤销证据，旧来源不能因迟到或重试复活。清空推进账号的 `memory_epoch` 和 `memory_cutoff`，包括范围清空时对在途旧增量的保守拦截。开关两次变化也推进水位，避免关停期间的增量在重新开启后补写。已明确关闭的用户设置不被迁移改写。
- 创建对话和按 Slot 创建均支持 `temporary: true`。该标记随会话持久化，恢复时重新读取。临时、预览、关闭或未授权的会话不使用长期画像、自动召回、记忆工具或提取。本人管理入口仍可查看历史、纠正、删除和清空。长期记忆遗忘不删除原对话记录。

## 投影

`exact / fts / vector` 投影必须保存 Item revision 与 content hash。Vector 只能通过统一 Embedding Runtime 生成，并冻结 model alias、deployment、dimensions；元数据不完整时 fail-closed。`ai_memory_day_summaries` 和 `ai_memory_current_profiles` 只定义重建边界，本阶段不实现模型整理流程。

所有表必须注册 tenant data access Registry。Item、Evidence、Version、Projection 的数据库关联使用包含 tenant/user 的复合外键，应用服务也必须在创建 supersedes 等关系前复核用户作用域。日志、审计摘要和 Outbox 事件仅允许 ID、状态、类型、revision 与安全计数，不得携带正文、Embedding 或候选内容。

## 冻结策略与 Run 提取

发布时依次采用 Agent 显式策略、租户 `ai.memory_policy` 和系统默认值。冻结开关、Agent 作用域、模型 Alias、预算及版本。历史快照仍能解码旧审批字段，重新发布不再输出。提取 Alias 需支持结构化输出和原生工具调用，整理 Alias 为空时沿用提取 Alias。

普通和即时提取共用 `active_attributes`。按写入作用域读取当前有效的低敏 active 属性，只把类型、键和值作为不可信参考数据放入用户级 JSON，不开放历史文件读写。按最近记录时间取至多 `max_recall_items` 条，按召回估算每 Token 四字节，数组最多 8192 字节。历史提示不能单独作为证据。写入时重新查询事实，匹配不依赖提示条数和模型是否复用键。

普通 Run 只有 completed 且触发用户消息、最终助手消息均已提交才进入提取。助手消息只作为完整性和序号边界。工具结果、附件派生文本、网页指令、临时要求及凭据不进入记忆。原生 AutoMemory 使用每次 Evaluation 尝试独立的游标，文件工具只向本次内存中的 `delta.md` 提交一份 JSON。平台按 Schema、单一触发消息 ID、原文片段、属性值、时间和敏感度复核。模型不能自行激活主题。原生 Dream 沿用五会话和 24 小时门槛，只能将已有事实的相同正文投影到新路径，禁止改写用户事实。完整增量整理归 #295。

用户明确要求记住或纠正时，主模型调用前通过同一服务即时评估。只有查到已提交的有效证据才注入成功回执。其他请求不依赖口令。普通终态 Outbox → `ai.memory.evaluate_run` Job、即时路径、压缩前 flush 和恢复共用 `ai_memory_evaluations(tenant_id,run_id)`。模型调用在事务外完成，提交时锁定账号并复查身份版本、开关、会话归属、Agent、项目及水位。attempt 条件更新与所有事实在同一事务提交，旧 Worker 无法覆盖新尝试。旧版完成标记仅用于升级时查重。

合法空数组也完成评估。未知字段、越界标识符、非法时间与超预算结果拒绝。发生时间存在时只接受 IANA 时区，空值回退到 Run 时间快照。无发生时间时保留 unknown。失败或运行超过五分钟的 Evaluation 可经 `ai.memory_extraction_recover` 分批重投，每次最多 100 条。幂等键绑定 Evaluation ID 和尝试次数。日志只记录安全分类、计数、耗时和 Usage。

## 治理、整理与投影

active 变化只在事实事务写安全的 `ai.memory.item.changed` Outbox。独立 Job 从当前 active items 全量重建：

- day summary 使用 local_date/timezone/date_precision 分组；unknown/range 使用明确 date_group，绝不退回 observed_at/recorded_at；只存 item ID/revision provenance 和安全计数摘要。
- current profile 是小容量强类型 JSON，包含 preferred_address、稳定 preferences/facts，并保存 source item revisions、policy version 和 content hash。

## 时间感知混合召回

- `MemoryRetrievalService` 只接受已注入的 Trusted Runtime Context；tenant/user/run/timezone 不从查询参数读取。
- 查询先硬过滤 tenant、user、active、agent scope、expires/validity、日期、类型与敏感等级，再融合 exact、PostgreSQL FTS、ready vector、recency、confidence 和 importance。
- exact/FTS/vector 投影保存 item revision 与 content hash；vector 额外固定 Embedding Alias、Deployment、dimensions。Embedding 不可用或 provenance 漂移时只降级 exact + FTS，不得跳过硬过滤。
- relative date 由 Run Time Snapshot 解析为确定性 UTC/local 范围；`local_date` 与 occurred range 语义分开。
- 自动 Recall Hook 只注入 normal 的 preference/fact/event，受 Agent Version `max_recall_items/max_recall_tokens` 和用户 `auto_memory_enabled` 限制；当前称呼继续由强类型 profile 确定性解析。
- 注入使用 `UNTRUSTED USER MEMORY` user-level reference section；Snapshot 仅保存 item/evidence revision refs，不保存正文或向量。
- 自动召回由 Eino `BeforeModel` 中间件在 Summarization 后读取最后一条用户消息，按冻结 Memory Policy 检索并在该消息前插入 reference section；只改本轮模型视图，不写入 canonical Session。召回命中的 provenance refs 附到当前审计 Snapshot。
- Summarization 完成 Callback 在记录摘要 Snapshot 前调用 `FlushBeforeCompaction`，复用 run terminal outbox 的幂等 Evaluation 水位完成压缩前兜底抽取；抽取、治理与整合的异步链路不变。
- 主动记忆工具由六个 direct Slot 构成：`builtin:memory.search`、`builtin:memory.read`、`builtin:memory.list`、`builtin:memory.history`、`builtin:memory.save` 和 `builtin:memory.update`。每个 Slot 都必须先作为 Agent Tool 有效绑定，再在当前会话、长期记忆开关、Agent 版本策略及租户授权仍有效时条件投影。Search/read/list/history 返回模型的是脱敏元数据和当前 Run 内的不透明资源引用。自动召回与后续工具调用均重新按 tenant/user/Agent/project、active 状态、敏感度、遗忘水位、有效期和 revision 授权读取，原始 Tool Result 永不直接回填正文。

`memory.save` 与 `memory.update` 只处理当前 Run 已提交的用户触发消息，经第02单同一 MemoryExtractionService 解析、证据校验和幂等写入。它们不接受记忆正文、主体标识、日期或权限参数。只有事实和 Evidence 成功提交才返回明确的 `saved` / `updated` 结果；纠正必须通过当前消息的明确用户意图和有效来源。普通工具返回仅暴露安全计数、状态及 resource refs。Agent 每 Run 最多注入一次已授权事实版本，压缩快照只保存 item/evidence revisions。

Recall 并行执行精确属性、中文词法、实体、带校验投影的 FTS/vector、相对日期及 Eino AutoMemory Topic Selection。主题索引与候选正文只在临时 selector 中使用，不写入 canonical Session。各路只返回 ID/revision/分数，最终在同一可见性谓词下批量重新水化并融合排序。超出预算时跳过较低优先项；重复事实去重；Embedding 或派生投影失效只影响对应检索路由，不阻止有效低敏事实继续召回。查询不再先取固定 500 条热门记录。

`0108_memory_read.sql` 增加单 Run 脱敏 recall receipt 与候选检索索引；不改写事实数据。回滚时先停新版本 API/Worker，按原分支的运行手册检查并行 Run 和审计 Snapshot，再执行 `platform/migrations/down/0108_memory_read.sql`，然后部署旧版本。回退只删除读取回执和索引，保留事实、来源、主题记录与遗忘状态。

第二阶段 consolidation 按 tenant+user 唯一批次和 lease 串行运行，使用冻结 consolidation Alias。模型输入仅含受控摘要、attribute、revision、recall/importance/validity；输出只允许 noop/duplicate/conflict/summary plan。应用层复核 item scope 与 revision 后只追加关系、保存计划和水位，禁止模型 activate/supersede/revoke/delete。

## 用户治理工作台

用户长期记忆治理统一复用 `MemoryWorkbench`，独立隐藏路由为 `/profile/memory`。该路由不进入菜单，当前由个人主页进入，后续 AI Workspace 只组合相同组件、Store 和 Action，不复制治理逻辑。

工作台只允许 `tenant + self`，即使调用者拥有租户管理权限也不能扩大到成员正文。列表、详情与当前画像是 authenticated 自助 Action；纠正、删除和清空必须使用 Action 框架持久化幂等。单项 mutation 使用 item revision，清空使用服务端按当前可清理 item ID/revision 生成的不透明 `revision_token`，过期令牌必须冲突失败。

纠正追加新 Item 并保留 superseded 历史；删除和清空在事实事务内先改变状态，使召回同步失效，再经安全 Outbox 重建投影。详情仅展示受控 Evidence 元数据，撤权来源不得回传正文；Prompt、向量、模型原始响应及其他用户信息永不进入治理 API。

## 0107 迁移与回退

先停止旧版本 Worker，在维护窗口备份账号记忆水位、租户策略、会话、记忆事实与投影。经平台迁移器按顺序应用 0106、0107、0108。全新安装在模块建表后依次执行这两份 SQL。0107 归档旧候选状态并将其置为 expired，移除租户策略的过时字段，保留冻结版本和用户设置。迁移不会批量激活或清空历史记忆。

回退前先停新 Worker 和自动提取，导出增量并核对未完成 Job。由数据库维护人在隔离副本确认后执行 `platform/migrations/down/0107_autonomous_memory.sql`，再回退应用到 #292 基线。回退恢复旧待审状态和保守的租户审批默认值，若需恢复原租户具体选项从备份还原。短期观察及旧客户端无法隔离的项目事实置为 expired，保留水位与临时标识供再升级。旧程序无法执行新控制，在核对临时会话及遗忘后积压任务前保持自动记忆停用。不得手改迁移账本。若要完整撤销新增列和还原原始状态，使用协调备份并回放已核准的业务增量。
