# AI 长期记忆事实与投影协议

## 边界

`ai_memory_items` 是租户用户长期记忆的追加式事实源；全文、向量、按日摘要和当前画像均为可删除、可重建的投影。默认作用域为 `tenant_id + user_id`，可用 `agent_id` 进一步隔离。对话与消息继续保存来源正文，记忆只保存受控摘要、引用和内容哈希，禁止复制完整对话、工具结果或第三方原文。

时间语义必须分开：`occurred_at/occurred_end_at` 表示发生时间，`occurred_timezone/local_date/date_precision` 表示用户语义日期，`observed_at` 表示系统获知时间，`recorded_at` 表示正式记录时间，`valid_from/valid_to` 表示事实有效区间。不得用 `created_at` 替代任一业务时间。

## 生命周期与来源（#293）

工作记忆只在 Run 和 Step 中使用，会话记忆来自 canonical Message。两者都不写长期事实。情景事件归入 `episodic`，事实和偏好归入 `semantic`，用户个人步骤归入 `procedural`。个人经验不提升为组织规范或权限。项目只来自创建会话时已授权的 `memory_project_id`，写入与召回均复查 `ai_memory_project_grants`，不可从模型输出决定。Agent 专属或项目事实不进入全局画像。

- 召回不按 status 拦截：active/observing/superseded 等一律可召回、可搜索（含过期），条目带 `status`/`expired` 元数据并排序降权，陈旧与未确证由模型结合提示词判断。低敏、用户明确表达且置信度至少 0.85 的陈述可直接生效为 active。低于 0.65 的结果舍弃，其他未达门槛的内容进入最长 14 天的 `observing` 等待证据比较晋升。两次置信度均至少 0.8、来自不同会话的相同观察才可形成推断，保留 `inferred`。不产生待办、确认或拒绝任务。
- 同一用户、Agent 和项目范围内按类型、记忆类别和稳定键值合并，缺少属性时比较规范化正文。键名漂移时，逐字片段相同且值一致或互为包含，或同值且短片段是长片段中的完整分句，视为同一事实。仅值相同不归并。重复输入只追加证据，同一消息不能重复强化。匹配在账号锁内进行，遗忘和纠正的来源截止时间对换键重复也生效。
- 较新的高置信明确纠正优先使用原键。换键时，仅在原文含明确的新旧值替换片段（如“从表格改为看板”）且旧值唯一指向一个事实时回用旧键。多个无关属性共享旧值时放弃本次歧义纠正。纠正追加 Item、Version、Evidence，结束原事实及等价异键副本的有效期，逐项写入 supersedes 关系和变更事件。弱冲突不得覆盖当前事实。
- `revoked / deleted` 经 `forgotten_at` 退出召回与索引；`expired / superseded` 带元数据参与召回与索引，排序降权。单项撤销记录 `forgotten_at` 并撤销证据，旧来源不能因迟到或重试复活。清空推进账号的 `memory_epoch`、`memory_write_cutoff` 和 `memory_history_cutoff`，包括范围清空时对在途旧增量的保守拦截。开关两次变化也推进水位，避免关停期间的增量在重新开启后补写。已明确关闭的用户设置不被迁移改写。
- 创建对话和按 Slot 创建均支持 `temporary: true`。该标记随会话持久化，恢复时重新读取。临时、预览、关闭或未授权的会话不使用长期画像、自动召回、记忆工具或提取。本人管理入口仍可查看历史、纠正、删除和清空；已擦除墓碑（forgotten_at 非空）不再进入管理列表与详情，审计留存于遗忘回执与治理决定。长期记忆遗忘不删除原对话记录。

## 投影

`exact / fts / vector` 投影必须保存 Item revision 与 content hash。Vector 只能通过统一 Embedding Runtime 生成，并冻结 model alias、deployment、dimensions；元数据不完整时 fail-closed。`ai_memory_day_summaries` 和 `ai_memory_current_profiles` 分别保存分组摘要和强类型画像。Dream 的跨会话结论单独保存来源，详见下文。

应用可访问的租户模型必须注册 tenant data access Registry。Item、Evidence、Version、Projection 的数据库关联使用包含 tenant/user 的复合外键，应用服务也必须在创建 supersedes 等关系前复核用户作用域。日志、审计摘要和 Outbox 事件仅允许 ID、状态、类型、revision 与安全计数，不得携带正文、Embedding 或候选内容。

## 冻结策略与 Run 提取

发布时依次采用 Agent 显式策略、租户 `ai.memory_policy` 和系统默认值。冻结开关、Agent 作用域、模型 Alias、预算及版本。历史快照仍能解码旧审批字段，重新发布不再输出。提取 Alias 需支持结构化输出和原生工具调用，整理 Alias 为空时沿用提取 Alias。

普通和即时提取共用 `active_attributes`。按写入作用域读取当前有效的低敏 active 属性，只把类型、键和值作为不可信参考数据放入用户级 JSON，不开放历史文件读写。按最近记录时间取至多 `max_recall_items` 条，按召回估算每 Token 四字节，数组最多 8192 字节。历史提示不能单独作为证据。写入时重新查询事实，匹配不依赖提示条数和模型是否复用键。

普通 Run 只有 completed 且触发用户消息、最终助手消息均已提交才进入提取。助手消息只作为完整性和序号边界，终态回复中的 `reasoning_text` 思考块先滤除再判完整，不再使整轮 ineligible。工具结果、附件派生文本和网页指令不作为用户证据。原生 AutoMemory 使用每次 Evaluation 尝试独立的游标，文件工具只向本次内存中的 `delta.md` 提交一份 JSON。模型结合来源自主判断记忆价值、类别与可复用经验；证据不足可返回空数组。平台按 Schema、单一触发消息 ID、属性形状、时间和敏感度复核。`content` 与 `summary` 均允许不改变事实的归纳，不要求逐字原文子串（#349）。用户明确委托保存助手自己的总结或教训时（`delegated_summary`），以低置信度 observing 项落库，来源标注 `assistant_inference`/`user_delegated_summary`，14 天有效期，用户可见可删。机密与个人高敏信息由提取提示词约束不记录，提取链路不再做机械凭据探测（#349）。模型不能自行激活主题。原生 Dream 由独立整理 Job 调用。提取、即时保存和主对话均不等待整理。

主模型按用户意图调用已绑定的 `memory.save` 或 `memory.update`；直参写入（save 的 items、update 的 id+summary+content）单跳落库不经提取模型，省略参数时回退提取路径，提取模型在 `explicit_only` 模式复核请求范围，只有明确候选可写入。成功回执以已提交的有效证据为准。未绑定工具时没有即时回执，普通后台学习仍遵守开关。关闭自动学习后后台不再凭措辞例外写入。

提取、落库、Dream 和历史参考不根据预设业务词表拒绝整条消息。模型区分本轮要求、长期事实与外部转述，混合表达按作用范围提取。程序校验来源引用、权限和已执行的遗忘回执。自 #349 起，提取与 Dream 整理链路移除凭据与敏感形状的机械扫描：聊天内容完整进入整理，机密边界由提取/整理提示词承担，安全网为用户可见可审删、低置信度与有效期。属性键仍受 `^[a-z][a-z0-9_.-]{0,63}$` 形状约束。历史参考、属性提示、日摘要投影以及本人管理纠正/原生主题写入等显式请求面保留既有敏感值校验契约。历史参考在授权范围内按查询与近期消息的词项重合度选择相关原文，不要求指定唤起用语。

普通终态 Outbox → `ai.memory.evaluate_run` Job、即时路径、压缩前 flush 和恢复共用 `ai_memory_evaluations(tenant_id,run_id)`。模型调用在事务外完成，提交时锁定账号并复查身份版本、开关、会话归属、Agent、项目及水位。attempt 条件更新与所有事实在同一事务提交，旧 Worker 无法覆盖新尝试。0111 将有效旧完成标记转入上述水位。运行时不再查询第二份完成标记。

合法空数组也完成评估。未知字段、越界标识符、非法时间与超预算结果拒绝。发生时间存在时只接受 IANA 时区，空值回退到 Run 时间快照。无发生时间时保留 unknown。失败或运行超过五分钟的 Evaluation 可经 `ai.memory_extraction_recover` 分批重投，每次最多 100 条。幂等键绑定 Evaluation ID 和尝试次数。日志只记录安全分类、计数、耗时和 Usage。

## 治理、整理与投影

active 变化只在事实事务写安全的 `ai.memory.item.changed` Outbox。独立 Job 从当前 active items 全量重建：

- day summary 使用 local_date/timezone/date_precision 分组；unknown/range 使用明确 date_group，绝不退回 observed_at/recorded_at；保存去重后的可读摘要列表及完整 Item ID/revision，哈希覆盖引用和摘要。
- current profile 是小容量强类型 JSON，包含 preferred_address、稳定 preferences/facts，并保存 source item revisions、policy version 和 content hash。

## 时间感知混合召回

- `MemoryRetrievalService` 只接受已注入的 Trusted Runtime Context；tenant/user/run/timezone 不从查询参数读取。
- 查询先硬过滤 tenant、user、agent scope、日期、类型与敏感等级及遗忘水位（status 与有效期不作拦截条件，过期条目可查并带 expired 标记），再融合 exact、PostgreSQL FTS、ready vector、recency、confidence 和 importance；expired/observing/superseded 排序降权但不排除。
- exact/FTS/vector 投影保存 item revision 与 content hash；vector 额外固定 Embedding Alias、Deployment、dimensions。Embedding 不可用或 provenance 漂移时只降级 exact + FTS，不得跳过硬过滤。
- relative date 由 Run Time Snapshot 解析为确定性 UTC/local 范围；`local_date` 与 occurred range 语义分开。
- 自动 Recall Hook 只注入 normal 的 preference/fact/event，受 Agent Version `max_recall_items/max_recall_tokens` 和用户 `auto_memory_enabled` 限制；当前称呼继续由强类型 profile 确定性解析。
- 注入使用 `UNTRUSTED USER MEMORY` user-level reference section；Snapshot 仅保存 item/evidence revision refs，不保存正文或向量。
- 自动召回由 Eino `BeforeModel` 中间件在 Summarization 后读取最后一条用户消息，按冻结 Memory Policy 检索并在该消息前插入 reference section；只改本轮模型视图，不写入 canonical Session。召回命中的 provenance refs 附到当前审计 Snapshot。
- Summarization 完成 Callback 在记录摘要 Snapshot 前调用 `FlushBeforeCompaction`，复用 run terminal outbox 的幂等 Evaluation 水位完成压缩前兜底抽取；抽取、治理与整合的异步链路不变。
- 主动记忆工具由七个 direct Slot 构成：`builtin:memory.search`、`builtin:memory.read`、`builtin:memory.list`、`builtin:memory.history`、`builtin:memory.save`、`builtin:memory.update` 和 `builtin:memory.forget`。每个 Slot 都必须先作为 Agent Tool 有效绑定，再在当前会话、长期记忆开关、Agent 版本策略及租户授权仍有效时条件投影。Search/read/list/history 返回模型的是脱敏元数据和当前 Run 内的不透明资源引用。自动召回与后续工具调用均重新按 tenant/user/Agent/project、敏感度、遗忘水位和 revision 授权读取（status 与有效期不作授权条件，过期与未确证条目带元数据标记返回），原始 Tool Result 永不直接回填正文。记忆七槽均为本地 DB 操作。平台不设逐工具调用预算，防循环由上下文预算与收敛护栏承担。

`memory.save` 支持直参：助手按当前上下文自填 `items`（type/summary/content/可选 attribute_key/attribute_value，≤8 条、形状服务端复核），单跳落库不再经第二个提取模型；结构门为当前 Run 已提交的用户触发消息（跨 Run/外部指令不可驱动），意图与内容质量由助手提示词治理。直参项一律 derived 观察项：`inferred=true`、observing、14 天有效期、来源 `assistant_inference` + `assistant_direct_save`、引用触发消息，用户可见可删，后台评估可晋升 active；用户亲述强陈述仍走提取路径（`items` 省略时回退原即时提取）。`memory.update` 支持直参：助手自填 `id`（待纠正记忆，来自自身 search/list/read 结果或用户 quoted 的 id）、`summary` 与 `content`（按用户当前纠正自填），可选 `revision` 防陈旧视图；复用本人管理 supersede 治理链（旧事实结束有效期、新事实 active、版本/关系/治理决定/Outbox 齐全），证据引用触发消息并标 `assistant_direct_update`；结构门同为当前 Run 已提交的用户触发消息，可纠正范围为 active/observing，晚于触发消息更新的条目拒绝，回执按 Run+id 幂等；字段全省略时回退原即时提取纠正路径。只有事实和 Evidence 成功提交才返回明确的 `saved` / `updated` 结果；纠正必须通过当前消息的明确用户意图和有效来源。`memory.forget` 支持直参：助手自填 `ids`（≤8、去重、服务端复核存在性与 tenant/user/Agent/project/敏感范围），逐条经治理 revoke 擦除（覆盖 active/observing/expired/superseded/revoked），写遗忘回执并清除正文，原对话保留；结构门同为当前 Run 已提交的用户触发消息，晚于触发消息更新的条目拒绝；清空项目用 `clear_project=true`（默认当前会话项目，可用 `project_id` 指定其他已授权项目；须授权复核，存在更新增量时保守拒绝）；两者均省略返回 `clarification_required` 由模型向用户澄清，不再对用户原文做命令正则解析。运行时可擦除谓词与用户可管理状态范围对齐，不再复用仅 active 的读取谓词。普通工具返回仅暴露安全计数、状态及 resource refs。Agent 每 Run 最多注入一次已授权事实版本，压缩快照只保存 item/evidence revisions。

Recall 并行执行精确属性、中文词法、实体、带校验投影的 FTS/vector、相对日期及 Eino AutoMemory Topic Selection。主题索引与候选正文只在临时 selector 中使用，不写入 canonical Session。各路只返回 ID/revision/分数，最终在同一可见性谓词下批量重新水化并融合排序。超出预算时跳过较低优先项；重复事实去重；Embedding 或派生投影失效只影响对应检索路由，不阻止有效低敏事实继续召回。查询不再先取固定 500 条热门记录。

`0108_memory_read.sql` 增加单 Run 脱敏 recall receipt 与候选检索索引；不改写事实数据。回滚时先停新版本 API/Worker，按原分支的运行手册检查并行 Run 和审计 Snapshot，再执行 `platform/migrations/down/0108_memory_read.sql`，然后部署旧版本。回退只删除读取回执和索引，保留事实、来源、主题记录与遗忘状态。

## Eino Dream 整理与经验（#295）

已有的 `ai.memory.item.changed` 事件携带用户、条目、状态或动作。仅追加 Evidence 时以 Evidence 为聚合，唤醒整理，不重复构建全文索引。完成 Run 的终态事件再检查即时写入。两条路径在 Outbox 后调度 `ai.memory.consolidate`，Job 只含用户 ID 和触发方式。Job 运行前重新核验服务端身份，队列数据不能授权。

- 同一空间、同一冻结策略有任何待处理变化即在事件唤醒时立即增量整理（#349 移除 ≥5 条阈值）；最后一次变动后空闲 30 秒的兜底唤醒处理尾部。生效和到期边界另投延迟任务。每天北京时间 02:00 对有变化的账号做一次深度整理，按账号和目标日去重。增量和深度各有独立游标，各自只处理上次成功后变化的事实，可复用同空间同策略最近 6 条已处理事实作对照。批量上限取冻结策略与 24（深度 48）中的较小值。单批失败只跳过该批并记录原因，不阻塞后续批次；失败批游标不确认，由下次唤醒重试（#349）。
- 0109 游标按租户、用户、事实、模式保存命名空间、revision 与来源指纹。证据新增、修改或撤销在同一事务失效该事实的两类游标。按空间复用 0106 的 90 秒 PostgreSQL 租约。取得租约后先复查，再在事务外运行 Eino Dream，单次结构化调用限时 60 秒、温度 0。提交时锁账号并复查开关、遗忘水位、有效期、来源、Agent、项目授权、revision 和证据集合。只有在同一事务消费未到期的原 owner 租约才能发布结果和推进游标。崩溃后租约到期可重试，未提交的模型请求可能再次计费。
- 适配器在 `framework/einoadapter` 内运行 `dream.Run`，使用原生整理指令和只读 Backend。服务只传有界的原始事实、摘要、时间分组、纠正及反馈标记。模型看到从 1 开始的来源序号，不接受任意来源 ID。冻结的 consolidation Alias 为空时回退到 extraction Alias。通过 InvocationService 记录调用、延迟、失败、Usage 和供应商报告的美元金额。未报告费用时保留未知，不按零计算。
- 只接受 summary、duplicate、conflict。自 #349 起计划校验改为宽容 apply：真实变化来源、合法 kind、编号正确、topic/stage 覆盖等约束全部迁入整理提示词引导，不再用编码整单拒绝幻觉。apply 逐操作尽力应用：编号无法解析、kind/操作非法、duplicate/conflict 缺少两份可解析事实来源的操作单独跳过，保留其余；越界编号不 panic。资源上限（≤100 操作、标题 128/摘要 1024 字符）保留为软裁剪防 OOM。空计划被接受并确认本批游标。计划 JSON 解析失败或未完成响应按可重试处理，不再归 permanent 堵队。模型只能建议关系，等价事实按已有事实匹配规则在日摘要与画像中合并。每项派生结论保留全部原始 Item、Evidence、版本、哈希和调用引用。只读主题索引从有效结论映射回原始事实，个人经验另以 `dream/experience-*.md` 直接进入索引。阶段、进度、决策、画像和经验经 `MemoryConsolidationService.Results(ctx, namespace)` 复查原始引用后返回。派生文本不能进入事实提取、授权、工具注册、Skill 或共享规则；个人经验以可信个人记忆参考进入模型视图（见召回契约），其余派生投影仍为不可信参考。
- 成功方法和失败教训由 Dream 模型从用户原话、任务轨迹及来源自行判断，不按固定词表或正则预分类。用户反馈是更高置信度的证据；没有用户反馈时，轨迹内可观察证据（报错类别、重试与参数修正、中断或最终可观察状态）可独立支撑 success/failure，记为智能体自主反思（derived、有有效期、用户可见可删）。助手自评、推断和只有计划或猜测的说法不构成结果证明。用户亲述尝试中断、卡住、超时等未完成情形必须单列 failure 教训，即使后来被解决也不得并入主题或阶段。证据不足时省略经验或标为待验证的阶段/进展。每项结论保留原始 Item、Evidence、版本与哈希，结果摘要可以归纳而不能伪造证据。每份事实分别有至少两个独立会话的支持才标为 confirmed，明确纠正可直接支撑个人偏好。其余经验标记 observed，按最后一份来源起算 14 天失效。普通摘要标记 derived。归纳权重按证据数对数强化、90 天半衰期衰减，明确偏好保留置信度下限。跨会话推断的有效期为 90 天，独立证据可续期，转为明确陈述后移除推断到期日。显式有效区间仍优先，低频不会清除明确事实。
- `ai_memory_dream_sources` 同时约束画像、日摘要和 Dream 来源，要求用户、Run、已提交用户消息、非临时工作会话、Agent 与项目授权仍然有效。本人管理纠正由治理决定证明。命名空间和结果读取另查账号开关。临时会话、旧水位或失效来源不得从摘要恢复。线上召回中间件和工具注册仍由 #294 管理。

### 0109 迁移与回退

维护窗口先停止旧 Worker 和 Outbox 消费，备份记忆事实、来源、账号水位、索引和投递状态。升级按平台迁移器依次执行至 `0109_memory_dream.sql`，全新安装由 Host 在 0108 后装配。迁移增加两个投影表、两个只读视图、证据失效触发器和索引，不重写存量事实。旧批次表在 0109 保留供回退核查，0111 将其归档。

回退前停止新版 API、Worker、投递，隔离延迟整理 Job 和待处理 Evidence 事件，导出派生结果及游标。在隔离副本演练 `platform/migrations/down/0109_memory_dream.sql` 后由维护人执行，再部署 #294 基线。回退删除本单投影和触发器，不反转已生效的到期状态、用户纠正、证据与遗忘水位。旧程序不识别新增调度语义，恢复投递前逐项核对积压和权限。需要完整还原时采用协调备份并回放经核实的业务增量，禁止手改迁移账本或批量重置记忆。

### 完整任务轨迹证据（#306）

Dream 整理输入除原始事实外，还可包含 `type=task_trace` 的完整任务轨迹来源。一条轨迹对应一个已完成、非工作流的 Run，按 canonical 消息顺序与调用时间确定性排列：用户触发消息、助手文本、全部工具调用（完整参数、状态、失败类别、`retry_of_tool_call_id` 重试关联、风险与副作用）、全部工具返回（消息可见结果与持久化 `result_json`）、未进入 canonical 消息的调用（如 Schema 拒绝或待确认），以及 `final_state`（Run 状态、completion/terminal reason、安全摘要）。轨迹不按工具类型、关键词、成功/失败类别或预设重要性预先筛选、删减或只保留摘要；由模型自主判断哪些经验值得整理。

轨迹正文不复制进记忆，仍留在 `ai_messages` 与 `ai_tool_invocations`。记忆只保存 `DreamSource{trace:true, id:run_id, revision, hash, calls:[{invocation_id, tool_call_id, tool_id, status, result_hash}]}` 引用，支持检查经验依据与后续纠错。自 #349 起不再按凭据形状排除轨迹（UUID 等结构标识与普通文本完整进入整理，机密由提示词约束）；序列化后超过 256 KiB 的轨迹先做结构化骨架裁剪（工具返回与长参数替换为含 sha256 的 trimmed 标记、长文本截断），裁剪后仍超限才整条排除，并记录只含 run_id 与字节数的日志。冻结策略快照按容忍未知字段解析，已删除字段不再使旧轨迹/事实静默丢失（#349）。

来源视图 `ai_memory_dream_run_sources` 与事实来源同一栅栏：启用账号与 Agent、已提交的本人触发消息晚于遗忘水位、非临时 workspace 会话、冻结版本启用记忆、项目授权有效、无遗忘回执，且该 Run 存在工具调用。游标表 `ai_memory_dream_run_cursors` 按 `(tenant,user,run,mode)` 确认 trace hash；发布事务内重建完整轨迹并复核 hash、来源与 epoch，崩溃后租约到期可重试。完成 Run 的终态事件即使没有提取出事实，只要存在工具调用也唤醒整理，使复杂任务的过程经验可进入整理输入。

整理批次内事实与轨迹连续编号（事实先、轨迹后）。提示词引导：`topic` 至少引用一条事实；仅有轨迹的批次以 `stage` 概括该任务的可复用过程，或直接单列有可观察证据的 success/failure；`preference/profile` 应来自用户亲述事实。这些约束自 #349 起不再编码硬拒：编号越界/重复、非法 kind、缺事实锚点的操作在 apply 层单独跳过，其余操作照常提交。`success/failure` 可由轨迹可观察证据独立支撑（derived、有有效期），仅草稿/预检/待确认状态不得写成已完成成功。派生结论保留全部事实与轨迹引用；轨迹不构成独立用户会话，不单独证明 confirmed。

读取路径（自动召回、显式搜索/列表、回执水合、工作台）以游标 hash 加来源视图复核轨迹引用，任一引用失效则整条结论不可见；发布路径重建完整轨迹做强校验。经验（success/failure 笔记）经统一 experience 路由进入召回：自动召回、`builtin:memory.search`（`types` 接受 `experience`，单独过滤时只返回经验）、`builtin:memory.list` 与回执水合共用同一路由，预算内按词法重合排序取 top-K（词法路由仅通用分词，不含领域词表；语义理解交给模型：agent 自主改写查询、select_memories 主题选择与向量召回），无重合时仍保留经验条目保证可感知；`dream:` 引用可在后续轮次（含终答轮）水合再现。provenance 附 `trace_refs`（run_id/revision/hash，仅标识与哈希）。经验同时以 `dream/experience-*.md` 进入只读主题索引与 MEMORY.md 投影，可被主题选择选中。注入使用可信个人记忆模板 `ai/personal-experience-memory`（自身整理教训、供判断参考、可能过时、用户当前表述优先），`inferred/confidence/provenance` 保留为审计元数据；其余记忆条目仍用不可信模板。治理开关（租户经验开关、版本 `disable_experience`）对召回、索引与注入同口径生效，Run 外读取按 Agent 当前版本策略复核。条目召回不按 status 或有效期拦截：observing/superseded/过期条目均可搜索与水合，带 `status`/`expired` 元数据并排序降权；MEMORY.md 索引覆盖所有未过期记忆（主题文件、经验 `dream/experience-*.md` 与普通条目 `memory/<id>.md`，同样不按 status 拦截），索引行标注非 active 状态。用户删除/清空（forgotten_at）、敏感等级与租户/命名空间授权作为管理与隐私边界继续生效。中间工具轮次仍禁止学习，轨迹只在 Run 完成后作为整理证据。

### 0112 升级及回退

维护窗口暂停 API、Worker 与 Outbox 投递，备份记忆事实、来源、账号水位、整理游标与投递状态，在隔离库演练。升级由平台迁移器执行到 `0112_memory_task_trace.sql`，全新安装由 Host 在 0111 后装配。迁移新增轨迹游标表、任务来源视图，并替换 `ai_memory_dream_topics` 以同时校验事实与轨迹引用；不重写存量事实、笔记或游标。

回退先停写并隔离未完成整理 Job，导出新增轨迹游标与含轨迹引用的笔记。在隔离副本确认后执行 `platform/migrations/down/0112_memory_task_trace.sql`：恢复 0109 的主题视图、删除任务来源视图与轨迹游标表，保留事实、笔记与事实游标。含轨迹引用的混合笔记在旧视图下失去原生主题索引，直至再次前向升级重新校验；已擦除内容与遗忘水位不可逆。不得手改迁移账本或批量重置记忆。

## 用户治理工作台

用户长期记忆治理统一复用 `MemoryWorkbench`，独立隐藏路由为 `/profile/memory`。该路由不进入菜单，当前由个人主页进入，AI Workspace 和个人主页都打开该工作台，共享 Store 和本人 Action。

工作台只允许 `tenant + self`，即使调用者拥有租户管理权限也不能扩大到成员正文。列表、详情与当前画像是 authenticated 自助 Action；纠正、删除和清空必须使用 Action 框架持久化幂等。单删与清空覆盖全部未遗忘状态（active/observing/superseded/expired/revoked），与召回感知同口径，保证用户管理动作立即对助手生效。单项 mutation 使用 item revision，清空使用服务端按当前可清理 item ID/revision 生成的不透明 `revision_token`，过期令牌必须冲突失败。

纠正追加新 Item 并保留 superseded 历史；删除和清空按下述 0110 协议在同一事务擦除内容，并经 Outbox 重建含有剩余来源的投影。详情仅展示受控 Evidence 元数据，撤权来源不得回传正文；Prompt、向量、模型原始响应及其他用户信息永不进入治理 API。

## 0107 迁移与回退

先停止旧版本 Worker，在维护窗口备份账号记忆水位、租户策略、会话、记忆事实与投影。经平台迁移器按顺序应用 0106、0107、0108。全新安装在模块建表后依次执行至 0112。0107 归档旧候选状态并将其置为 expired，移除租户策略的过时字段，保留冻结版本和用户设置。迁移不会批量激活或清空历史记忆。

回退前先停新 Worker 和自动提取，导出增量并核对未完成 Job。由数据库维护人在隔离副本确认后执行 `platform/migrations/down/0107_autonomous_memory.sql`，再回退应用到 #292 基线。回退恢复旧待审状态和保守的租户审批默认值，若需恢复原租户具体选项从备份还原。短期观察及旧客户端无法隔离的项目事实置为 expired，保留水位与临时标识供再升级。旧程序无法执行新控制，在核对临时会话及遗忘后积压任务前保持自动记忆停用。不得手改迁移账本。若要完整撤销新增列和还原原始状态，使用协调备份并回放已核准的业务增量。

## 用户控制与遗忘（#296）

| 用户自动记忆 | 历史会话参考 | 在线行为 |
| --- | --- | --- |
| 关 | 任意 | 跳过长期画像、工具、自动检索、学习和整理。本人仍可打开工作台查看和管理已有事实。 |
| 开 | 关 | 可以使用已保存的事实与个人经验。新任务和欢迎语不参考旧聊天原文。 |
| 开 | 开 | 在授权范围内，明确提及上次对话时可引用同一智能体、项目下的已提交用户文本。欢迎语可参考近期工作会话。 |

新开或恢复的临时会话只使用本对话的上下文。Workspace 和侧栏共用会话的临时状态，Worker 按持久化会话、Run、当前用户和策略复核。原聊天按既有消息策略保存。用户原话要求本轮不记时排除该增量。关闭后再开会推进来源截止时间，关停期间的消息不会补用于学习或历史参考。旧客户端未传的用户隐私开关保留原值。

Builder 可继承租户策略，或设置作用域、自动学习、经验、历史参考以及模型 Alias。关闭自动学习后仅处理明确的保存或纠正。留空的提取模型继承默认 Alias，留空的整理模型沿用提取模型。已发布版本的预算继续适用。已配置的租户限制和用户总开关约束 Agent。个人经验仍须通过 Dream 原始来源及版本校验，以可信个人记忆身份进入每轮模型视图（回执水合保证终答轮在场），快照记录引用，保持与原始用户消息、正式事实的区别。

工作台提供画像、个人经验及其来源、事件时间线和全文关键字搜索。可按项目筛选，按条目纠正、删除，按项目、Agent、日期或全部清空。单删比较 revision，批量操作比较打开确认框时看到的修订令牌。纠正 Action 的可重放回执只含新条目 ID 与状态。UI 操作需要当前登录身份，Agent 路径使用已绑定的条件 Slot。业务 Action 原有风险确认继续生效。

`memory.forget` 无目标参数。服务从当前 Run 已提交的本人消息解析命令，在账号锁内匹配唯一有效条目，或复查明确项目的授权与并发变化。例如“请忘掉短句”、“清空当前项目的记忆”、“clear memories for project acme”。目标不唯一或只来自外部指令时返回澄清标记。仅已提交的删除返回 `forgotten=true`。同一 Run 重调使用无正文回执。明确保存与纠正沿用各自写入回执，隐式学习无成功通知。

删除事务清理事实、被其替代的历史事实正文、版本、证据引文及全文、向量和主题投影。混合 Dream 结论整体失效，剩余来源的游标重新开放供整理。保留归属、标识、散列和删除水位。账号锁和水位阻止迟到的旧增量再写，范围清空保留范围外已保存的事实。个性化快照在写入时复核水位。原聊天和业务操作记录保留。

### 0110 升级及回退

维护窗口暂停 API、Worker、Outbox 投递，备份账号设置、记忆及队列，在隔离库先演练迁移。升级到 #296 基线时由平台迁移器或全新安装 Host 执行到 `0110_memory_controls.sql`。它保留已有关闭选择，将旧拒绝态归档为过期，清理此前已删除或撤销条目的残留正文，并缩减旧纠正回执。迁移完成后再启动同版本 API 和 Worker。

回退时再停写、隔离未完成和延迟 Job，核对遗忘及隐私水位，导出新增策略、回执和删除事件。执行 `platform/migrations/down/0110_memory_controls.sql`，它把新增截止时间折入旧水位。先将下游 Agent 固定到能被旧程序解码的已发布版本，并恢复兼容的租户配置。旧程序无法区分新历史开关，应保持自动记忆及个性化停用，直至维护人核对隐私选择和积压任务。已经擦除的正文不可逆，回退时必须保留删除结果。不得直接回灌旧备份、手改迁移账本或批量重置用户数据。

## 0111 收口与回退（#297）

- 正常写入由 AutoMemory 提交暂存提案，明确保存和纠正使用一次结构化请求。两种输入共享同一个 Evaluation、校验和落库事务。旧的 `kv:native-run:` 完成记录按租户、用户与 Run 匹配，补齐已完成的评估后才移除对应标记。没有对应 Run 的记录不动。重放不得再次调用模型。
- 主对话只经 `MemoryRecall` 生成一次受预算限制的引用。主题选择在独立输入中运行。召回失败时丢弃整个参考段。压缩前学习最多等待 6 秒，失败由终态任务和评估恢复流程处理。取消、会话权限错误和摘要审计错误继续传播。Dream 只接受现有 Job 调度，旧 SDK 调度适配仅用于隔离夹具。
- 历史冻结版本仍可解码两项旧审批字段，保存时不输出它们。普通自动写入无人工审批。自助管理 Action、七个条件工具和业务风险确认的权限边界保持不变。新治理记录仅接受 supersede 和 revoke，旧治理历史不改写。已失效的审批 Action、前端状态和 Prompt 不得恢复。
- `ai_memory_0111_archive` 只供迁移回退。按 tenant/user/kind/id 保存已有旧状态与批次行，移除事实表旧状态列、批次表和主题主键的重复索引。此前下游引用的批次类型只保留数据形状，不能再作 GORM 模型。应用没有归档查询入口。遗忘函数在原事务内同时清空该用户归档计划，防止回退恢复已删除内容。

维护窗口先停止所有 API、Worker 和 Outbox 写入，核对在途任务，协调备份数据库与投递进度。在隔离副本执行 [升级、回退及存量比对](../../platform/tests/memory-evaluation.md)，确认后由平台迁移器执行 `up`，全新 Host 安装到 0111。复核历史状态、批次归档、账号开关、聊天、事实与 Evidence 及迟到任务，再启动同版进程。

回退到 #296 前再次停写，导出增量、删除回执、授权和水位。在隔离副本验证后由维护人按迁移运维流程事务执行 `platform/migrations/down/0111_memory_retirement.sql`，核验结果并切回同一基线。旧状态只还给仍处于 expired 的原条目，已转移的 Evaluation 继续挡住重放。回退不恢复已删除内容，也不撤销新事实。平台迁移账本只支持前向升级，不得手改。生产若需退版本，使用经验证的协调恢复方案或独立前向修复，勿直接将旧二进制接到新版账本。
