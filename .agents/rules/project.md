# 仓库私有规则（ainp）

本文件归仓库所有，`agent-rules sync` 永不覆盖。团队通用规则见 `main.md` 及其关联规则；本文件承载 ainp 专属约定与冲突裁决。

## 仓库与远端

- ainp 是平台仓库，ERP 是首个下游业务应用；业务装配见 `downstream-composition`。
- 主平台为自建 Gitea（`origin`，用 `gt`）；`github` 远端为 GitHub 镜像，推送同步需用户明确指示。
- 自动编码/自动审查等智能体工作流由组织全局接管（`yzxingtu/internal-agent-skills` 的 `.gitea/scoped_workflows`），本仓库不保留本地副本；工作流改动去组织仓库提 PR。

## 与通用规则的冲突裁决

- 旧 `github-issues-workflow`（可交付工作必须建 Issue、远端仅用 `gh`）已废止删除；Issue/PR 工作流统一按组织 `remote-workflow` 执行（按意图选择载体，平台自适应 gh/gt）。
- 旧「远端用 gh」约束由通用规则「按平台选工具」取代。
- `copilot-code-review` 仅适用于 GitHub 侧 PR；Gitea 侧审查与收口按 `remote-workflow`。

## 领域规则索引（要点 + 详规）

规则只留要点，细节以 `docs/` 为准；通用开发硬约束（公共封装优先、模块边界、统一日志、测试归 `tests/`）见 `development-constraints`，此处不重复。

- `binary-deployment`：原生二进制/OSS/ECS 发布部署；默认 plan、显式 apply，维护窗口与应用/数据库回滚边界不可省略；下游部署文件同步/锁定/漂移门禁 → `docs/development/deployment-baseline.md`
- `api-response`：API 信封与错误码 → `docs/development/api-response.md`
- `validation`：强类型请求 DTO 与验证分层 → `docs/development/validation.md`
- `list-query`：列表查询接入边界 → `docs/development/list-query.md`
- `action-metadata`：Action / 菜单注册 → `docs/development/action-metadata.md`
- `auth-context`：多租户与鉴权上下文 → `docs/development/auth-context.md`
- `identity-contract`：身份字段分类与后台账号公开契约 → `docs/development/identity-contract.md`
- `tenant-data-access`：TenantDB/GuardedDatabase/SystemDB、Registry、Callback、Repository、受控 SQL、复合约束与全仓门禁 → `docs/development/tenant-data-access.md`
- `authentication-and-session`：Authenticator / Identity / Session / refresh 轮换；渠道禁止旁路签 Token → `docs/development/authentication-and-session.md`
- `audit`：审计最小集 → `docs/development/audit.md`
- `backend-layout`：后端目录与模块边界 → `docs/development/backend-layout.md`
- `ai-capability-packages`：AI 能力域拆包与 Facade 生命周期 → `docs/development/ai-capability-packages.md`
- `code-sets-and-status`：CodeSet、状态机与字符串常量 → `docs/development/code-sets-and-status.md`
- `role-management`：租户角色、权限目录与管理员保护 → `docs/development/role-management.md`
- `i18n`：后端多语言 → `docs/development/api-response.md`
- `frontend-i18n`：前端多语言 → `docs/development/frontend-stack.md`
- `datetime-display`：用户可见时间展示 → `docs/development/datetime-display.md`
- `settings-system`：管理端 `SettingService` Action；业务只读类型化 Provider，禁止散落 JSON/直写表 → `docs/development/settings-system.md`
- `object-storage`：`ObjectStore` / `BuildKey`；禁止业务拼路径或按 provider 分支 → `docs/development/object-storage.md`
- `attachments`：元数据 + prepare/transfer token + AccessPolicy；禁止文件进 JSON、禁止未注册 resource_type → `docs/development/attachments.md`
- `frontend-attachments`：Client/队列/Field；禁止拼 key、禁止附件中心 → `docs/development/frontend-attachments.md`
- `transactional-outbox`：同事务写事件；禁止直写 outbox 表 / 同步双写 Redis → `docs/development/transactional-outbox.md`
- `background-jobs`：经 Outbox 入队；禁止业务直连 Asynq → `docs/development/background-jobs.md`
- `idempotency-concurrency`：Mutation Action 必须评估幂等；并发更新资源必须用 revision；行锁必须经 dblock → `docs/development/idempotency-concurrency.md`
- `notifications`：业务禁止直连渠道 SDK；必须注册 Definition/变量 Schema/渠道模板；可靠通知走 Outbox → Orchestrator → Job；模板安全限制；站内通知与 toast 分离 → `docs/development/notifications.md`
- `ai-live-testing`：真实大模型测试经 `AINP_TEST_LLM_BASE_URL/API_KEY/MODEL` 环境变量显式启用，未设置必须 skip；地址/模型放 Gitea Actions Variables、密钥放 Secrets 并经工作流 env 注入，禁止写入仓库/日志，与编码代理自身的 `OPENAI_*` 变量严格区分 → `platform/tests/README.md`
- `ai-model-providers`：业务只引用 Alias；Provider Type/能力交集/Secret/Discovery 均 fail-closed → `docs/development/ai-model-providers.md`
- `ai-model-runtime`：统一 Generate/Stream、Adapter Registry、Invocation 与敏感信息边界 → `docs/development/ai-model-runtime.md`
- `ai-image-runtime`：图像生成统一 ImageRuntime、OpenAI 兼容适配、Invocation 与下游注入 → `docs/development/ai-image-runtime.md`
- `ai-video-runtime`：任务型三段式 VideoRuntime、视频计量与附件引用 → `docs/development/ai-video-runtime.md`
- OpenRouter 图像协议 `openrouter_image`：调用前依据目录 `image_parameters` 校验，精确 `usage.cost` 入 Invocation；不得从 OpenRouter `endpoints` 推断上游协议 → `docs/development/ai-image-runtime.md`
- `ai-embedding-runtime`：统一 Embed、批量向量协议、Invocation 与禁止旁路供应商 → `docs/development/ai-embedding-runtime.md`
- `ai-multimodal`：Content Parts、附件安全解析、媒体预算与不可信派生文本 → `docs/development/ai-multimodal.md`
- 会话历史附件：按 Run 构造有界原生媒体工作集和确定性 ID/revision Manifest；未选历史媒体不读取、不发送 Provider，历史文档只按需查看，canonical 附件事实不得改写 → `docs/development/ai-conversations.md`
- `tool-runtime`：常驻 search/load、动态 Schema 投影、Handle、确认与调用事实 → `docs/development/tool-runtime.md`
- `agent-management`：Contract/Definition/不可变 Version、ownership、Alias 与 Tool Binding 边界 → `docs/development/agent-management.md`
- `agent-slots`：代码注册 Slot、分层覆盖、fail-closed 解析与 Conversation 固定 Version → `docs/development/agent-slots.md`
- `ai-conversations`：固定 Agent Version、追加消息、幂等、ContextAssembler 与 Snapshot 边界 → `docs/development/ai-conversations.md`
- `ai-knowledge-runtime`：附件来源、owner/visibility、索引元数据、Agent 绑定与检索重鉴权 → `docs/development/ai-knowledge-runtime.md`
- `ai-context-compaction`：模型预算、确定性缩减、结构化摘要、质量校验与压缩深度 → `docs/development/ai-context-compaction.md`
- `ai-agent-runtime`：Run/Step 状态机、lease、Outbox→Job、确认暂停与可靠恢复 → `docs/development/ai-agent-runtime.md`
- `runtime-context`：服务端身份、Run 时间快照、Prompt 临时注入与消费边界 → `docs/development/runtime-context.md`
- `page-context`：页面 Provider、服务端 Resolver、Run 不可变快照与工具推荐不扩权 → `docs/development/page-context.md`
- #315 的通用页面兜底按菜单路由契约重验可见性，专属 Resolver 优先，帮助指针由 Host 统一附加。下游继承与回退见 `docs/development/page-context.md`，验收见 `platform/tests/page-context-315.md`。
- `global-ai-assistant`：应用壳入口、单例 controller、共享 Surface 与身份清理 → `docs/development/global-ai-assistant.md`
- `navigation-search`：Menu Registry 唯一事实源、实时授权投影、稳定路径与词法搜索 → `docs/development/navigation-search.md`
- `ai-memory-runtime`：追加式时态事实、来源证据、投影与当前召回边界 → `docs/development/ai-memory-runtime.md`
- Issue #293 起，普通记忆自主生效，不产生确认或拒绝任务。业务 Action/Tool 风险确认独立生效。Run 水位、遗忘、临时对话和迁移回退见 `docs/development/ai-memory-runtime.md`，Eino 依赖边界见 `docs/development/issue-292-eino-memory-boundary.md`。
- #295 的 Dream 按租户、用户、Agent 和项目空间协调。派生主题和经验只作个人参考，不能成为新证据、权限、Skill 或共享规则。写回与读取复核来源、版本、授权和遗忘水位，调度及 0109 回退见 `docs/development/ai-memory-runtime.md`。
- #296 在 #294 六个有条件绑定的记忆 Slot 上新增 `builtin:memory.forget`。用户自动记忆总开关、历史参考、临时会话及租户限制在读取和后台写回时复核。遗忘只接受本人明确指令，处理混合来源并在同事务清理正文与派生投影。契约与 0110 回退见 `docs/development/ai-memory-runtime.md`。
- #297 的唯一注入、评估水位、七个工具和 Dream 边界见 `ai-memory-runtime`。0111 回退见同名开发文档，评测与杨明锋产品手验见 `platform/tests/memory-evaluation.md`。
- `prompt-management`：Markdown 源文件、编译内嵌、启动校验、模板安全与受信开发热重载 → `docs/development/prompt-management.md`
- `runtime-assets`：Prompt/i18n 内嵌、owner 命名空间、冲突门禁、安全摘要与显式开发 reload → `docs/development/downstream-composition.md`
- `mcp-oauth`：官方 SDK、独立 audience、PKCE、Grant 与实时授权边界 → `docs/development/mcp-oauth.md`
- `release-versioning`：Tag 唯一事实源、统一 BuildInfo、CI 与部署校验 → `docs/development/release-versioning.md`
- `downstream-composition`：公开 Host、同一模块声明、命名空间迁移与子模块 Tag → `docs/development/downstream-composition.md`
- 下游平台资源服务契约：只经 `framework/platformresource`，禁止深层 system 导入 → `downstream-composition` / `attachments` / `identity-contract` / `notifications`
- `migration-adoption`：一次性历史内嵌分叉受控接管；禁止手工改账本 → `docs/development/migration-adoption.md`
- `frontend-stack`：前端栈与图标协议 → `docs/development/frontend-stack.md`
- `frontend-table-actions`：列表行操作统一 `useTableActions`/`TableActions`（文字链接+分隔线+⋯+红字 Popconfirm），动作模型冻结为兼容契约 → `docs/development/frontend-table-actions.md`
- `frontend-status-tag`：状态/类型/枚举/健康/风险标签统一 `StatusTag`/`renderStatusTag`（软底+圆点+同色文字、明暗 token、AA 对比），kind 集合与色板冻结为兼容契约，CodeTag 经其渲染 → `docs/development/frontend-status-tag.md`
- `frontend-theme-contract`：主题面受控（仅 primary 可编辑 + 受控品牌预设包，语义 token/圆角 6/vertical 232/64 锁定，store guard + 持久化迁移，门禁并入 #392） → `docs/development/frontend-theme-contract.md`
- `icon-library` → `docs/development/icon-library.md`
- `frontend-branding`：产品品牌与 Logo 单一源资产 → `docs/development/frontend-branding.md`
- `frontend-downstream-composition`：管理后台下游编译期装配（仅 Vue 管理后台） → `docs/development/frontend-downstream-composition.md`
- `copilot-code-review`：只负责中文语义反馈，不替代合并门禁与人工审批（仅 GitHub 侧） → `docs/development/copilot-code-review.md`
