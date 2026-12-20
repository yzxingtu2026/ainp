# Issue #315 验证步骤

## 编码轻量自检

环境使用仓库 go.mod 的 Go 1.25.6、Node 22.14.0 和 pnpm 10.5.0。在平台目录执行以下命令。

```sh
go build ./...
go vet ./framework/pagecontext ./framework/menu ./framework/app ./tests
go test ./tests -run '^(TestPageContext|TestSystem(User|Role)PageContext|TestAgentRunPageContext|TestHelp|TestSlot|TestNavigation)' -count=1 -v
```

该筛选包含 PostgreSQL 用例。配置缺失时输出 SKIP，统计时单独记录。纯内存用例覆盖两个通用页面、账号/角色/审计专属页面、按权限派生 hints、撤权、realm、搜索性、父链、路由歧义、伪造 refs/UI state、8 KiB 与帮助字段预算、语言回退、use case 前缀裁剪和专属优先。

在下游 Go 示例目录执行以下命令。现有默认 Contract 贡献测试同时检查真实订单模块注册的菜单、帮助版本与业务动作提示，覆盖读写角色及撤权。

```sh
go run github.com/yzxingtu2026/ainp/platform/cmd/ainp-archcheck --profile downstream --modules-root ./modules --tests-root ./tests
go test ./tests -run '^TestExternalModuleContributesAtomicAICreateToDefaultContract$' -count=1 -v
go build ./...
```

在前端目录执行以下命令。Vitest 与 Node runner 分别运行，覆盖最小 Envelope、Provider 单槽位、路由切换、深拷贝与反馈归属。Vitest 使用下游示例的实际 owner-scoped 页面注册以及动态菜单。

```sh
pnpm typecheck
pnpm exec vitest run tests/page-context.test.ts src/views/ai/workspace/use-workspace.test.ts tests/workflow/editor.test.ts
pnpm exec tsx --test tests/page-context.node.test.ts
pnpm test:request-error-boundary
pnpm test:list-page-overflow
pnpm build
pnpm build:downstream-example
```

## 审查数据库与真实运行验收

按 `platform/tests/README.md` 配置隔离 PostgreSQL、Redis 和真实模型变量。数据库账号需要创建临时 schema 的权限。模型使用 `AINP_TEST_LLM_*`，密钥由测试环境注入。

`go test ./tests -run '^TestLivePageContextReadsHelpBeforeCreate$' -count=1 -v -timeout 3m` 使用真实 Eino 模型与授权帮助 Slot，验证先读 help_ref 指向的配方，再将仅在正文出现的 reference 提交给隔离创建夹具。测试配置缺失时跳过。产品 API/Worker、浏览器与真实业务写入按下列步骤执行。

1. 配置 `AINP_TEST_DATABASE_DSN` 后复跑上述 Go 筛选。执行 `TestPageContextWorkflowEditorAutomaticallyReceivesListHelpPostgres`，检查专属工作流 Resolver 的资源引用和 hints，以及 `ai.workflows` 帮助指针。只有 `workflow.get` 的 actor 保留可信资源，帮助指针按列表权限过滤。
2. 启动当前提交的 API 和独立 Worker，使用系统设置页与附件页分别发起助手 Run。检查 `ai_agent_runs.page_context_json` 中 `page_type`、`route_name`、`help_ref.menu_id/version/locale/use_cases` 和工具提示。设置页对应 `system.settings`，附件页对应 `system.attachments`。按 PageHelp Registry 记录实际版本。
3. 对账号、角色、审计页分别执行 list/detail/create/edit 中支持的模式。检查原 refs、revision、摘要和错误处理，并检查自动附加的帮助。使用跨租户 ID、过期 revision、撤权账号复跑。
4. 在工作流编辑器使用有权的真实模型，要求“根据当前页面帮助，为我创建一个草稿流程，先准备方案”。记录工具调用顺序，核对复杂写操作之前已成功调用 `navigation.help`，参数 menu_id 来自当前快照。换到设置页、附件页或下游订单页复跑创建/编辑类请求。帮助版本、工具顺序、确认记录和结果以脱敏证据保存。
5. 使用只读与无菜单权限账号复跑。检查 Run 快照中对应 hints 与 HelpRef，调用帮助工具时核对实时授权结果。对未加载工具、Agent Scope 外工具与风险操作继续执行既有授权和确认回归。
6. 在 `platform/examples/downstream` 和 `frontend/examples/downstream-admin` 组合运行订单页。菜单 `example.orders`、组件 `view.example_orders`、后端动作与帮助已在示例注册。以 `orders:read + orders:create` 发起 Run，检查 `orders.batch_create` 提示和 1.0.0 帮助指针。移除创建权限后检查写工具提示，移除读取权限后检查最小降级快照。
7. 同一个幂等键重试 Start，并进行暂停、确认继续、Worker 恢复和对话切换，核对同一 Run 的快照 JSON。新 Run 才使用新的帮助版本和权限投影。canonical 消息内容与已有队列、取消、SSE 行为按现有用例验收。
8. 浏览器在 KeepAlive 页面、弹窗、页面转场、独立 Workspace 与全局 Sidebar 中发送消息。核对当前路由身份、专属编辑状态和反馈目标。以支持的旧数据和历史 Run 复跑恢复流程。
9. 在审查容器执行平台与下游完整回归，分别记录失败和跳过。性能验收对照 main，使用相同菜单数量、权限分布与并发负载测量 Start 延迟和快照字节，保存 p50/p95、样本数及环境。

```sh
# platform/
go test ./... -count=1 -timeout 90m
# platform/examples/downstream/
go test ./... -count=1 -timeout 30m
```

## 回退验证

将 API、Worker 和前端切回上一版发布物，读取既有 Schema 1.0 Run 并验证历史对话和恢复流程。数据库沿用现有 JSONB 结构。确认进行中 Run 的处理策略与部署维护窗口一致，并记录切换前后的版本和 head SHA。
