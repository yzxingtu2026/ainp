# #374 知识库摄取配置校验

## 编码自检

在 `platform/` 运行：

```sh
go build ./...
go test ./tests -run 'TestKnowledge|TestCodeSetI18nIsComplete|TestModulePackageArchitecture|TestTenantDataAccess' -count=1 -v
```

新增测试在 `ai_knowledge_ingestion_admission_test.go`。数据库夹具使用 `AINP_TEST_DATABASE_DSN` 指定的 PostgreSQL + pgvector，账号需建/删临时 schema 权限；缺失时明确 SKIP，不能当作验收通过。仅使用假模型，Outbox 为真实事务写入，不启动 Redis dispatcher。

- `AdmissionWithoutEmbedding`：空值和空白 Alias 的创建、换源和注册重试 Handler 均返回 `10001` 与独立错误键；Document、链接和 Outbox 不变，其他 owner 不获配置诊断。
- `AdmissionRechecksConfiguration`：在首次查询后用测试回调清空配置，覆盖预检已读旧值但事务重读必须拒绝的三个入口。
- `DeleteWithoutEmbeddingKeepsCleanup`：空值/空白不级联摄取，仍解绑、删除并写 cleanup；有 Alias 时仍产生一个级联摄取事件。
- `MissingEmbeddingRaceAndRecovery`：入队后清空 Alias；不调用 Resolver/Embedding、不预留伪造 Deployment 的版本，返回 permanent 并持久化 `embedding_missing`；补齐 Alias 后通过注册重试入口写事件，同一 Worker 读取最新配置并发布 ready，启用成功。
- `DraftWithoutEmbeddingRemainsLegal`：建库允许空模型，原启用闸的错误键保持不变。中英文新键由既有 `TestKnowledgeMigrationModelsActionsAndI18n` 覆盖。

前端在 `frontend/` 运行：

```sh
corepack pnpm install --frozen-lockfile
corepack pnpm typecheck
corepack pnpm exec eslint src/views/ai/knowledge/index.vue src/locales/langs/en-us.ts src/locales/langs/zh-cn.ts src/typings/app.d.ts
corepack pnpm test:request-error-boundary
corepack pnpm test:list-page-overflow
```

## 审查验收

按 `README.md` 的测试环境契约准备隔离 PostgreSQL + pgvector、Redis、真实 Embedding Alias、API、Outbox dispatcher 和独立 AI Worker；不要使用编码代理的模型凭据。

1. 运行上述数据库用例并确认无 SKIP，再运行 `go test ./...` 全回归，单列缺配置的 live 子项。
2. 通过 HTTP/助手工具创建空模型 draft；分别用 `Accept-Language: zh-CN` 和 `en` 创建文档、换源、重试。应得到 `code=10001`、`message_key=ai.knowledge.embedding_required_for_ingestion` 与对应语言提示。比对 Document revision/状态/附件绑定不变，摄取 Outbox 和 JobRun 无新增。配置写入后这些入口恢复；草稿、配置、启用全流程回归。
3. 停止 Worker 后在有模型时创建文档，清空 draft Base 的模型配置，再启动 Worker。对应 JobRun 应一次永久失败，category=`embedding_missing`、stage=`knowledge.embedding`，Document failed 且同分类；不调用供应商，不预留无 Deployment 的 IndexVersion，不自动空转重试。反向在执行前补齐模型，或失败后补齐并手动重试，应调用真实 Embedding 并发布 ready。核对旧 ready 版本及其他文档不被此失败破坏。
4. 在空模型、含两个文档的 draft 删除一个文档。删除成功，产生 cleanup 并实际清理派生数据，但不产生针对剩余文档的必败摄取作业；配置模型后的同场景仍级联重建。重投事件/Job 验证幂等，不绕过租户和 owner 边界。
5. 浏览器检查失败状态提示“未配置向量模型”，切换中英文；补配置重试后提示清除。助手创建/换源失败应直接消费本地化 API 错误，不能仍宣称入队成功。记录 API/独立 Worker 的 head、JobRun/事件数量、模型调用次数与耗时。此变更仅多一次持锁 Base 重读，无新表/设置/模型调用；记录并发换配置/摄取请求的锁等待与延迟，避免只做单进程验证。

## 迁移与回退

本次不改 schema、不 seed 数据、不新增租户默认设置。回退此提交即可恢复代码和语言资源；历史 `embedding_missing` 是既有受控分类字段的合法值，无需改数据。回退会恢复旧版本对空模型作业的重试行为，先暂停相关摄取消费并补齐模型配置，再恢复 Worker。无需删除文档、旧索引或测试。

## 本轮编码自检记录

基线 `f85c5561568bf863bf53cd0bb215a12251a9e705`，Go 1.25.6、Node 22.14.0、pnpm 10.5.0。

- 通过：`go build ./...`、`go vet ./modules/ai/knowledge ./tests`；上述 Go 选择集 27 个顶层用例通过。
- 通过：前端 typecheck、修改文件 oxlint、知识库页面 ESLint（`--max-warnings=0`）、请求错误边界与列表溢出检查。
- 失败：`corepack pnpm exec oxfmt --check src/views/ai/knowledge/index.vue src/locales/langs/en-us.ts src/locales/langs/zh-cn.ts src/typings/app.d.ts` 返回 1，前三个文件已有格式差异。将同一基线的三个原始文件写入临时目录，再以同一 oxfmt 版本检查，同样返回 1 并列出同三文件。改动块遵循格式，保留存量格式以免引入无关大范围 diff；未将该检查计为通过。ESLint 对 `.ts` 文件提示无匹配配置，故 `.ts` lint 由 oxlint 覆盖，未把忽略计为通过。
- 未验证：15 个 PostgreSQL 用例（含本次新增 5 个）因未配置 `AINP_TEST_DATABASE_DSN` 跳过；Redis 实际出队、多进程、真实 Embedding、浏览器、完整回归和性能验收交审查按上述步骤执行。跳过不计通过。
