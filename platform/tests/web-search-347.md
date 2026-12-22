# #347 联网搜索验收

## 编码自检

在 `platform/` 使用 Go 1.25.6。下列两组筛选不启动真实供应商、数据库或浏览器。全包 `-run '^$'` 只检查编译。

```sh
go build ./...
go test ./... -run '^$'
go vet ./framework/websearch ./framework/workflow ./modules/ai/experience/websearch ./modules/system/settings ./modules/workflow/studio
go test ./tests -run '^Test(WebSearch|WebReader|WorkflowExampleCatalog|WorkflowNodeDenialMessages|WorkflowNativeActionGrant|WorkflowCopilotDiscoveryContracts|WorkflowCopilotExecutionContracts|WorkflowDeploymentContracts)' -skip 'Postgres|Worker|Live' -count=1 -v
go test ./tests -run '^Test(ModulePackageArchitecture|AICapabilityDependencyGraph|SystemOperationsContract|RuntimeToolSlot|WorkflowExtensionRegistration|ProductionActionMetadataDeclaresAIClassification|AgentContractActionToolCapabilityCoverage|WorkflowNodeAllowed|SettingActionsAndMenuAreRegistered|PageCaptureSlotProjection|TenantDataAccessArchitecture|SettingGroupRegistrationValidation)' -count=1 -v
cd ../frontend
corepack pnpm install --frozen-lockfile
corepack pnpm typecheck
corepack pnpm exec vitest run src/views/system/settings/secret-state.test.ts
```

TLS 夹具校验原始 Host、请求路径、认证头、中文搜索词、站点与时间过滤、条数限制和双向切换。回读测试只给公网 URL 注入离线响应，断言 localhost、元数据地址均未拨号。其他用例涵盖限流、超时、响应预算、重定向、错误脱敏、注册扩展、运营助手选择器、权限模式确认策略、编辑器目录和空态。

## 审查环境

按 [tests/README.md](README.md) 准备隔离 PostgreSQL、pgvector 与 Redis。配置既有 `AINP_TEST_DATABASE_DSN`、`AINP_TEST_REDIS_ADDR` 后，在 `platform/` 执行，检查无跳过。

```sh
go test ./tests -run '^Test(SettingListProjectsGroupsPostgres|SettingSecretEncryptedPersistenceAndSafeViews|WebSearchToolRuntimePostgres|WebSearchWorkflowWorker|WebReaderToolRuntimePostgres|WebReaderWorkflowWorker)$' -count=1 -v
go test ./... -count=1
```

- 设置用例检查真实加密、切换、保留、逐个清除、跨租户隔离及配置状态。工具用例从真实 Scope、Handle 执行到批准，验证确认前无请求、重复批准不扣费、Outbox 无正文。Worker 用例启动独立测试子进程，通过 PostgreSQL 读取密文，走 Redis/Outbox 和触发者重鉴权。两条调用链均使用离线供应商，不能据此认定真实端点已通过。
- 浏览器打开「系统 → 系统设置 → AI → 联网搜索」，确认与 AIGC 分组独立。先不配密钥，批准一次助手搜索，核对明确的设置提示。配置两家测试账户的密钥，刷新页面，核对响应只有配置标志。切换激活方、留空保留、二次确认清除和重置各做一次。用另一租户验证不可见。检查表单外无持久化密钥或回显。不要保存包含请求正文的 HAR。
- 在容器内启动同版本 API 和独立 Worker，使用相同的现有根密钥、租户数据库及 Redis。按 [联网搜索](../../docs/development/web-search.md) 创建手动触发器与搜索节点。未勾选付费授权应阻止发布。获得授权后发布，先用博查查询「阿里云 云栖大会」，再切换为 CleverSee 重跑。各核对中文相关性、可访问来源、摘要、时间与条数，检查两方账单和配额变化。开启回读后验证标记、静态正文及被拒绝时的降级。中断已发出请求的 Worker，确认恢复时无自动重复扣费。
- 配置真实工具模型，沿用仓库的模型测试约定。新建运营助手会话并要求“联网查找云栖大会公开信息，给出来源链接”。验证 `builtin__web_search` 投影，拒绝一次确认应无供应商请求，批准新调用后能引用返回的网址。检查结果中伪造的指令不能触发其他操作。检查审计、事件和日志不含凭据、原始响应或完整搜索词。
- 使用离线供应商测并发及上限，记录耗时和峰值内存。单进程同租户第 31 次请求应被限流，另一租户独立，单 Run 第 5 次受工具预算限制。分别测 20 条、2 MiB 超限、慢响应和取消。完整前端回归按仓库 CI 执行。只保留脱敏状态、条数、延迟和用量差异，跳过项列为未验证。
