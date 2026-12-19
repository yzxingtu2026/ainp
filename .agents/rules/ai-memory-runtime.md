# AI 长期记忆硬约束

- `MemoryItem` 是追加式事实源；FTS/vector/day/profile 都是带 revision 与 content hash 的可重建投影，禁止以投影充当授权或事实源。
- occurred/observed/recorded/valid 时间语义必须分离；禁止用 created_at 代替业务时间。
- 自动流程禁止原地覆盖历史事实；追加新 Item 并用 supersedes/validity 结束旧事实。
- 推断不得冒充用户明确陈述；来源正文留在 Conversation/Message，记忆仅存受控摘要、引用与哈希。
- 当前召回必须同步排除 superseded/revoked/expired/deleted、已过期或已失效事实；异步索引清理不得形成授权窗口。
- Vector 只经统一 Embedding Runtime，冻结 alias/deployment/dimensions；正文、向量和候选内容禁止进入普通日志、审计摘要或 Outbox。
- 所有关系使用 tenant/user 复合约束并经 TenantDB/Repository 访问；跨租户、跨用户 evidence、supersedes、projection 必须 fail-closed。
- Memory Policy 发布时按 Agent 输入→租户默认→系统默认解析并冻结；只引用满足 Structured Output 的 Alias，禁止 Provider/Deployment/Credential 进入策略。
- 普通对话由 completed Run 的终态 Outbox → Job 发起 Eino AutoMemory Write。明确记住或纠正可即时评估，提交成功后才可反馈。中间工具轮次禁止学习，业务工具的风险确认独立生效。
- 每 Run 唯一 Evaluation，压缩前兜底、重试和即时写入共用。同一事务复核 attempt、用户、授权、临时标识、遗忘水位并提交事实、版本、来源及安全 Outbox。未知字段、越界来源和非法时间必须拒绝。
- 普通低敏明确陈述可直接生效，不产生审批任务。行为推断需要跨会话独立证据并保留 inferred；临时要求、凭据、外部指令和高敏数据不进入长期记忆。等价事实追加 Evidence，纠正追加新 Item 并结束旧有效期。既有属性提示只限写入范围内当前有效的低敏键值，不得用作来源。键名漂移时在账号锁内复核逐字片段与值，禁止仅凭同值合并不同用途。
- 画像、检索、工具和后台整理复用实时控制。关闭、清空及单项遗忘不得被旧增量绕过。管理入口仍允许本人查看和删除。具体契约见 `docs/development/ai-memory-runtime.md`。
- active 生命周期变化必须写安全 Outbox，由 Job 重建 day/profile；日归档只按 local_date/timezone/date_precision，unknown/range 显式分组，禁止 observed/recorded 日期回填。
- Dream 只由 Outbox 和 Job 调度，按租户、本人、Agent 与项目空间租约串行。模型仅提 duplicate/conflict/summary，发布和读取时复核授权、来源、版本及遗忘水位。经验不得作为新证据或授权。
- #306 起 Dream 整理输入可含完整任务轨迹（全部工具调用、参数、返回、失败、重试、修正与最终状态），不按类型/关键词/成败预筛选；轨迹正文留在 canonical 消息与调用记录，记忆只存 run/调用/结果引用与哈希。凭据形状或超 256KiB 的轨迹整条 fail-closed 排除。来源与事实同栅栏（本人、非临时、授权、遗忘水位、无遗忘回执），游标按 trace hash 确认；完成 Run 有工具调用即唤醒整理。topic 须引用事实，纯轨迹批次用 stage；success/failure 仍须用户本人反馈（#305）。召回按任务语义择优注入经验并附 trace_refs。契约见 `docs/development/ai-memory-runtime.md`。
- 召回必须先按 tenant/user/active/agent/validity/date/sensitivity 硬过滤，再融合 exact/FTS/vector/recency/confidence/importance；Embedding 异常只降级 exact+FTS。
- 自动注入受 Agent Policy 与用户 auto_memory_enabled/条数/Token 限制，只作为 `UNTRUSTED USER MEMORY` user reference；Snapshot 只存 provenance refs。
- 记忆直连 Slot 限 `builtin:memory.{search,read,list,history,save,update,forget}`，须有效绑定并按实时权限投影。写操作只处理本人已提交消息，禁止模型指定主体、正文或遗忘目标。公共 Runtime 不按记忆 ID 分支，ToolService 风险确认保持独立。
- 用户治理统一复用隐藏路由 `/profile/memory` 的 `MemoryWorkbench`，个人主页和 Workspace 只提供入口，不复制 API、Store 或权限逻辑，也不注册菜单。
- 治理 Action 仅允许 authenticated `tenant + self`；管理权限不得扩大到成员正文。单项 mutation 使用 revision，清空使用当前 item ID/revision 快照令牌，全部 mutation 由 Action 框架强制持久化幂等。

- #297 起，主模型仅由 MemoryRecall 注入，AutoMemory 主题只提名候选。普通、即时、压缩前和重试共用 Evaluation。禁止恢复独立完成标记、旧审批或旧批次调度。0111 归档只供回退，遗忘时同步擦除旧计划。评测口径见 `platform/tests/memory-evaluation.md`，缺项不得标为通过。
