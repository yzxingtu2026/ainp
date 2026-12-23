# #357 网页读取供应商验收

## 编码自检

从 `platform/` 执行。Go 1.25.6，前端使用 Node 22、pnpm 10.5.0。TLS 测试替换固定地址的传输层，网页目标使用公网数字地址，不连接真实供应商。

```sh
go build ./...
go test ./... -run '^$'
go vet ./framework/{setting,internal/webvendor,webreader,websearch,workflow} ./modules/{ai/experience/webreading,system/settings,workflow/studio}
(cd examples/downstream && go build -mod=readonly ./...)
go test ./tests -run '^Test(WebReader|WebSearch|SettingVisibleWhen|SettingActionsAndMenu|WorkflowExtensionRegistration|WorkflowNodeAllowed|PermissionMode)' -skip 'Postgres|Worker|Live|Browser' -count=1 -v
(cd ../frontend && corepack pnpm install --frozen-lockfile && corepack pnpm typecheck && corepack pnpm exec vitest run tests/setting-visibility.test.ts src/views/system/settings/secret-state.test.ts)
```

核对 Basic、full 直达 Scrape、空白正文与失败升级、密钥隔离、重定向拒绝、错误分类与有界脱敏、UTF-8 正文完整保留（无硬截断）、可配置响应上限超限报 `response_too_large`、公网守卫、回退、四种供应商组合、旧配置、付费确认和授权切换。空筛选只验证编译。

## 审查实测

1. 按 [README](README.md) 准备隔离 PostgreSQL、pgvector 和 Redis，设置既有 `AINP_TEST_DATABASE_DSN` 与 `AINP_TEST_REDIS_ADDR`。API 和 Worker 使用同一版本及同一凭据根密钥。在 `platform/` 执行以下命令。检查设置密文保存、租户 B 初始值、同一 Handle 从免费切到付费再切回、无授权阻止发布、独立 Worker 返回模拟 Scrape 正文和不可信标记。

   ```sh
   go test ./tests -run '^Test(SettingListProjectsGroupsPostgres|SettingSecretEncryptedPersistenceAndSafeViews|WebReaderProviderSwitchPostgres|WebReaderToolRuntimePostgres|WebReaderAliyunWorkflowWorker|WebReaderWorkflowWorker|WebSearchToolRuntimePostgres|WebSearchWorkflowWorker)$' -count=1 -v
   ```

2. 使用测试租户和已开通 ReadPage 两档的 IQS 账户，在系统设置切换博查和阿里云搜索、内置和阿里云读取。搜索或读取选择阿里云时仅显示一份阿里云密钥输入框，保存后只显示是否配置。博查搜索和阿里云读取同时启用时两把密钥各自保留。切回后验证另一租户、列表、审计和事件没有密钥、密文或原始响应。
3. 按现有模型测试契约配置真实模型，在新运营助手会话分别读取静态页 `https://example.com/` 和动态页 `https://quotes.toscrape.com/js/`。对后者指定 full，另用受控的静态空壳、异步填充正文的公开测试页验证 article 自动升级。逐次核对 warning 中的档位、fallback、具体段落和引文、untrusted、账单与配额。内置不确认，阿里云 ask 拒绝时无扣费，批准后才可调用，auto/full 无弹窗。博查搜索开启正文回读时核对最多前三条调用读取供应商。使用含提示注入的测试页验证模型不会遵循其中指令。
4. 在工作流画布创建手动触发器，输入 `url:string`，节点 `ai.web_read` 配置 `mapping.url=$input/url`。内置无授权发布并运行。切换阿里云后执行旧图不得扣费。新图未勾选付费授权时阻止发布，授权后按步骤 3 分别实测两种模式。检查创建者和触发者权限、故障恢复不重放、API 与独立 Worker 的事件及日志。清空密钥、模拟额度不足各测试一次，验证内置回退。按[开发文档](../../docs/development/web-reading.md)演练回退。
5. 用 [#346 步骤](web-reading-346.md)复测内置 Chromium 和真实公网读取。执行 `go test ./... -count=1`、前端完整 CI，记录并发读取的耗时、超时、资源与计费。未配置、跳过、仅得到静态壳或实际返回内置回退，均不能作为真实 ReadPage 验收通过的证据。
